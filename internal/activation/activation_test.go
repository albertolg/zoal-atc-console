package activation_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// The console this package needs around it: a flight somebody is flying, the
// positions published where it is, and somewhere for the inputs to go.

type flights map[string]flight.Record

func (f flights) Get(_ context.Context, flightID string) (flight.Record, bool, error) {
	record, found := f[flightID]
	return record, found, nil
}

type stations struct {
	published map[contract.Role]contract.StationView
	airspace  contract.StationView
	owned     bool
	// asked records the frequency each role's station was resolved with. The
	// directory can only prefer the position an aircraft is tuned to if it is
	// told that frequency.
	asked map[contract.Role]contract.FrequencyHz
	// covering is every position whose airspace contains the aircraft,
	// smallest first, where a test sets it.
	covering []contract.StationView
}

func (s *stations) Covering(context.Context, float64, float64, float64) ([]contract.StationView, error) {
	return s.covering, nil
}

func (s *stations) Resolve(_ context.Context, _ string, role contract.Role, tunedTo contract.FrequencyHz) (contract.StationView, bool, error) {
	if s.asked != nil {
		s.asked[role] = tunedTo
	}
	station, found := s.published[role]
	return station, found, nil
}

func (s *stations) Controller(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
	return s.airspace, s.owned, nil
}

func (s *stations) At(_ context.Context, facility string) ([]contract.StationView, error) {
	var out []contract.StationView
	for _, station := range s.published {
		if station.Facility == facility {
			out = append(out, station)
		}
	}
	return out, nil
}

// EnroutePosition knows no centre by its ID alone; namedCentres does.
func (s *stations) EnroutePosition(context.Context, string, contract.FrequencyHz) (contract.StationView, bool, error) {
	return contract.StationView{}, false, nil
}

// Reaches puts the aircraft within reach of every position published here.
func (s *stations) Reaches(_ context.Context, stationID string, channel contract.FrequencyHz, _ contract.AircraftState) (contract.StationView, bool, error) {
	for _, station := range s.published {
		if station.ID == stationID && station.FrequencyHz == channel {
			return station, true, nil
		}
	}
	return contract.StationView{}, false, nil
}

type pictures map[string]surveillance.Picture

func (p pictures) Picture(_ context.Context, facility string) (surveillance.Picture, bool, error) {
	picture, found := p[facility]
	return picture, found, nil
}

// timers is the in-memory twin of the Redis store: the same replace-on-schedule
// and leave-until-cleared behavior.
type timers struct {
	mu   sync.Mutex
	held map[string]activation.Timer
}

func newTimers() *timers { return &timers{held: map[string]activation.Timer{}} }

func (t *timers) Schedule(_ context.Context, timer activation.Timer) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held[timer.Key()] = timer
	return nil
}

func (t *timers) Cancel(ctx context.Context, timer activation.Timer) error {
	return t.Clear(ctx, timer)
}

func (t *timers) Clear(_ context.Context, timer activation.Timer) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.held, timer.Key())
	return nil
}

func (t *timers) Due(_ context.Context, now time.Time, _ int64) ([]activation.Timer, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var due []activation.Timer
	for _, timer := range t.held {
		if !timer.Deadline.After(now) {
			due = append(due, timer)
		}
	}
	return due, nil
}

func (t *timers) standing() []activation.Timer {
	t.mu.Lock()
	defer t.mu.Unlock()
	var held []activation.Timer
	for _, timer := range t.held {
		held = append(held, timer)
	}
	return held
}

type interest struct {
	mu         sync.Mutex
	roles      map[string][]contract.Role
	facilities map[string]string
	stations   map[string]string
	handed     map[string]contract.Role
	handedIDs  map[string]string
	channels   map[string]contract.FrequencyHz
	awaiting   map[string]contract.Role
	forgotten  []string
}

func (i *interest) Awaiting(_ context.Context, flightID string, role contract.Role, _ contract.FrequencyHz) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.awaiting[flightID] = role
	return nil
}

func (i *interest) Answered(_ context.Context, flightID string, role contract.Role) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.awaiting[flightID] == role {
		delete(i.awaiting, flightID)
	}
	return nil
}

func newInterest() *interest {
	return &interest{roles: map[string][]contract.Role{}, facilities: map[string]string{},
		stations: map[string]string{}, handed: map[string]contract.Role{},
		handedIDs: map[string]string{}, channels: map[string]contract.FrequencyHz{}, awaiting: map[string]contract.Role{}}
}

func (i *interest) Station(_ context.Context, flightID string, role contract.Role) (string, bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	station, known := i.stations[flightID+"\x1f"+string(role)]
	return station, known, nil
}

func (i *interest) Forget(_ context.Context, flightID string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	for key := range i.stations {
		if strings.HasPrefix(key, flightID+"\x1f") {
			delete(i.stations, key)
		}
	}
	for key := range i.facilities {
		if strings.HasPrefix(key, flightID+"\x1f") {
			delete(i.facilities, key)
		}
	}
	delete(i.handed, flightID)
	delete(i.handedIDs, flightID)
	delete(i.channels, flightID)
	i.forgotten = append(i.forgotten, flightID)
	return nil
}

func (i *interest) Handed(_ context.Context, flightID string, role contract.Role, stationID string, channel contract.FrequencyHz, _ time.Time) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.handed[flightID] = role
	i.handedIDs[flightID] = stationID
	i.channels[flightID] = channel
	return nil
}

func (i *interest) HandedContact(_ context.Context, flightID string) (string, contract.FrequencyHz, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.handedIDs[flightID], i.channels[flightID], nil
}

func (i *interest) Note(_ context.Context, flightID string, role contract.Role, facility, stationID string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if facility != "" {
		i.facilities[flightID+"\x1f"+string(role)] = facility
	}
	if stationID != "" {
		i.stations[flightID+"\x1f"+string(role)] = stationID
	}
	if slices.Contains(i.roles[flightID], role) {
		return nil
	}
	i.roles[flightID] = append(i.roles[flightID], role)
	return nil
}

func (i *interest) Facility(_ context.Context, flightID string, role contract.Role) (string, bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	facility, known := i.facilities[flightID+"\x1f"+string(role)]
	return facility, known, nil
}

// worked is a role that has been working this flight from a field, as a
// committed outcome would have recorded.
func (i *interest) worked(flightID string, role contract.Role, facility string) {
	_ = i.Note(context.Background(), flightID, role, facility, "")
}

func (i *interest) Roles(_ context.Context, flightID string) ([]contract.Role, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]contract.Role(nil), i.roles[flightID]...), nil
}

// streams records what was published and hands back what a reader asked for.
type streams struct {
	mu        sync.Mutex
	published map[string][]event.Envelope
	acked     []string
}

func newStreams() *streams { return &streams{published: map[string][]event.Envelope{}} }

func (s *streams) EnsureGroup(context.Context, string, string) error { return nil }

func (s *streams) Publish(_ context.Context, stream string, envelope event.Envelope) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published[stream] = append(s.published[stream], envelope)
	return envelope.ID, nil
}

func (s *streams) ReadNew(context.Context, string, string, string, int64, time.Duration) ([]event.Delivery, error) {
	return nil, nil
}

func (s *streams) ClaimStale(context.Context, string, string, string, time.Duration, int64) ([]event.Delivery, error) {
	return nil, nil
}

func (s *streams) Ack(_ context.Context, _, _ string, ids ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acked = append(s.acked, ids...)
	return nil
}

func (s *streams) inputs(t *testing.T, role contract.Role) []contract.Input {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contract.Input
	for _, envelope := range s.published[atcruntime.ControllerPilotStream(role)] {
		var input contract.Input
		require.NoError(t, json.Unmarshal(envelope.Payload, &input))
		out = append(out, input)
	}
	return out
}

const (
	groundChannel    contract.FrequencyHz = 121900000
	towerChannel     contract.FrequencyHz = 118800000
	centreChannel    contract.FrequencyHz = 132850000
	departureChannel contract.FrequencyHz = 128175000
)

var flying = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func console(t *testing.T) (*activation.Worker, *streams, *timers, *interest) {
	t.Helper()
	return consoleWith(t, stations{published: map[contract.Role]contract.StationView{
		contract.RoleGround: {ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
		contract.RoleTower:  {ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
	}})
}

func consoleWith(t *testing.T, published stations) (*activation.Worker, *streams, *timers, *interest) {
	t.Helper()
	known := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "CYOW",
		ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{
			LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true,
		},
	}}
	// Filed by the area the aircraft is in, not under its airport.
	area := surveillance.Cell(45.32, -75.67)
	seen := pictures{area: {
		FacilityID: area, Revision: 4, ObservedAt: flying,
		Tracks: []surveillance.Track{
			{ID: "own", FlightID: "flight-a", Class: contract.TrackParticipant, LastSeen: flying},
			{ID: "other", Class: contract.TrackParticipant,
				LatitudeDeg: 45.33, LongitudeDeg: -75.66, LastSeen: flying},
		},
	}}
	if !published.owned {
		published.airspace = contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}
		published.owned = true
	}

	return consoleOver(t, known, seen, &published)
}

// consoleWithStations is consoleWith over a directory of the test's own.
func consoleWithStations(t *testing.T, directory activation.Stations) (*activation.Worker, *streams, *timers, *interest) {
	t.Helper()
	known := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "CYOW",
		ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67},
	}}
	return consoleOver(t, known, pictures{}, directory)
}

func consoleOver(t *testing.T, known flights, seen pictures, published activation.Stations) (*activation.Worker, *streams, *timers, *interest) {
	t.Helper()
	out, held, noted := newStreams(), newTimers(), newInterest()
	worker, err := activation.NewWorker(known, published, seen, held, noted, out,
		activation.WorkerConfig{
			Consumer: "console-a", WorldInterval: 2 * time.Second,
			Now: func() time.Time { return flying },
		}, quiet())
	require.NoError(t, err)
	return worker, out, held, noted
}

func outcome(role contract.Role, out contract.Outcome) event.Delivery {
	return outcomeOf(role, "turn-1", out)
}

// publishedAs is the position ID Ottawa publishes for a role, the way a
// committed outcome names the position that decided it.
func publishedAs(role contract.Role) string {
	switch role {
	case contract.RoleGround:
		return "CYOW_GND"
	case contract.RoleTower:
		return "CYOW_TWR"
	case contract.RoleDeparture:
		return "CYOW_DEP"
	case contract.RoleApproach:
		return "CYOW_APP"
	case contract.RoleDelivery:
		return "CYOW_DEL"
	}
	return "CYOW_" + strings.ToUpper(string(role))[:3]
}

func outcomeOf(role contract.Role, inputEventID string, out contract.Outcome) event.Delivery {
	payload := atcruntime.OutcomeEvent{
		InputEventID: inputEventID, Role: role, FlightID: "flight-a",
		StationID: publishedAs(role), StateVersion: 1, Outcome: out,
	}
	envelope, _ := event.New(inputEventID+":outcome", event.TypeControllerOutcome, flying, payload)
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

// Ground's request to Tower for a runway crossing is carried to Tower.
func TestCoordinationReachesTheControllerItWasAddressedTo(t *testing.T) {
	worker, out, _, _ := console(t)

	err := worker.Outcome(context.Background(), "controller-outcome-ground", outcome(contract.RoleGround,
		contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "ground.crossing_request", From: contract.RoleGround, To: contract.RoleTower,
			Payload: []byte(`{"runway":"14","callsign":"TEST123"}`),
		}}}))
	require.NoError(t, err)

	inputs := out.inputs(t, contract.RoleTower)
	require.Len(t, inputs, 1)
	input := inputs[0]
	assert.Equal(t, contract.InputCoordination, input.Kind)
	assert.Equal(t, "turn-1:coordination:0", input.EventID)
	assert.Equal(t, "flight-a", input.Flight.ID)
	assert.Equal(t, "CYOW_TWR", input.Station.ID)
	assert.Equal(t, contract.RoleTower, input.Station.Role)
	require.NotNil(t, input.Coordination)
	assert.Equal(t, "ground.crossing_request", input.Coordination.Kind)
	assert.JSONEq(t, `{"runway":"14","callsign":"TEST123"}`, string(input.Coordination.Payload))
	assert.NoError(t, input.Validate())
}

// The controller sees the aircraft it is being asked about, not an empty world.
func TestACarriedInputCarriesTheWorldTheControllerNeeds(t *testing.T) {
	worker, out, _, _ := console(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
		}}})))

	input := out.inputs(t, contract.RoleTower)[0]
	assert.Equal(t, "TEST123", input.Flight.Callsign)
	assert.InDelta(t, 45.32, input.World.Ownship.LatitudeDeg, 1e-9)
	require.Len(t, input.World.Tracks, 1, "and not its own track among the traffic")
	assert.Equal(t, "other", input.World.Tracks[0].ID)
}

// A role nobody works anywhere near this aircraft gets nothing, and the
// controller that asked keeps its own answer for silence.
func TestCoordinationToAnUnstaffedRoleIsDropped(t *testing.T) {
	worker, out, _, _ := consoleWith(t, stations{published: map[contract.Role]contract.StationView{
		contract.RoleGround: {ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
	}})

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "ground.crossing_request", From: contract.RoleGround, To: contract.RoleTower,
		}}})))

	assert.Empty(t, out.inputs(t, contract.RoleTower))
}

func TestATimerAControllerSetIsScheduledAndCancelled(t *testing.T) {
	worker, _, held, _ := console(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Timers: []contract.TimerChange{{
			ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying.Add(20 * time.Second),
		}}})))
	require.Len(t, held.standing(), 1)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Timers: []contract.TimerChange{{
			ID: "tx:readback", Kind: "ground.readback_overdue", Cancel: true,
		}}})))
	assert.Empty(t, held.standing())
}

// A committed outcome records that its role is working this aircraft.
func TestAnOutcomeRecordsThatThisRoleIsWorkingTheFlight(t *testing.T) {
	worker, _, _, noted := console(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{NoActionReason: "nothing_to_do"})))

	roles, err := noted.Roles(context.Background(), "flight-a")
	require.NoError(t, err)
	assert.Equal(t, []contract.Role{contract.RoleGround}, roles)
}

func TestAPositionReportBecomesAWorldChangeForEveryControllerWorkingTheFlight(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleTower, "", ""))

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))

	for _, role := range []contract.Role{contract.RoleGround, contract.RoleTower} {
		inputs := out.inputs(t, role)
		require.Len(t, inputs, 1, "role %s", role)
		assert.Equal(t, contract.InputWorldChanged, inputs[0].Kind)
		require.NotNil(t, inputs[0].WorldEvent)
		assert.NoError(t, inputs[0].Validate())
	}
	assert.Empty(t, out.inputs(t, contract.RoleCenter),
		"a role that has never worked this aircraft has nothing to observe about it")
}

// Reports inside one window become one controller turn, because the picture has
// barely changed.
func TestReportsInsideOneWindowBecomeOneWorldChange(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))

	for _, at := range []time.Time{flying, flying.Add(200 * time.Millisecond), flying.Add(1900 * time.Millisecond)} {
		require.NoError(t, worker.Reported(context.Background(), telemetry(at)))
	}
	assert.Len(t, out.inputs(t, contract.RoleGround), 1)

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying.Add(2100*time.Millisecond))))
	assert.Len(t, out.inputs(t, contract.RoleGround), 2, "the next window is a new one")
}

// A report can wait: in a console that is behind, or with one that stopped. The
// flight is still shown, where it is now and dated when it was there, and not
// again for the reports that waited behind it.
func TestAReportThatWaitedShowsWhereTheFlightIsNow(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying.Add(-time.Hour))))
	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Equal(t, flying, inputs[0].OccurredAt)

	for _, ago := range []time.Duration{time.Minute, 0} {
		require.NoError(t, worker.Reported(context.Background(), telemetry(flying.Add(-ago))))
	}
	assert.Len(t, out.inputs(t, contract.RoleGround), 1)
}

// The flight's record is read off the same stream by another consumer, so it can
// be behind the report. What it shows is not passed off as newer than it is.
func TestAPositionIsNeverDatedLaterThanItWasObserved(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying.Add(20*time.Second))))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Equal(t, flying, inputs[0].OccurredAt)
}

// Two consoles following the same aircraft in the same window produce the same
// input, which the controller runtime deduplicates rather than handling twice.
func TestTwoConsolesInOneWindowProduceOneEventID(t *testing.T) {
	first, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, first.Reported(context.Background(), telemetry(flying)))

	second, other, _, alsoNoted := console(t)
	require.NoError(t, alsoNoted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, second.Reported(context.Background(), telemetry(flying.Add(300*time.Millisecond))))

	assert.Equal(t, out.inputs(t, contract.RoleGround)[0].EventID,
		other.inputs(t, contract.RoleGround)[0].EventID)
}

// A controller that set a deadline for itself is asked about it once it passes,
// on whichever console is running then.
func TestADueTimerBecomesAnInputForTheControllerThatSetIt(t *testing.T) {
	worker, out, held, _ := console(t)
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Timers: []contract.TimerChange{{
			ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying.Add(-time.Second),
		}}})))

	require.NoError(t, worker.FireDue(context.Background()))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Equal(t, contract.InputTimerFired, inputs[0].Kind)
	require.NotNil(t, inputs[0].Timer)
	assert.Equal(t, "tx:readback", inputs[0].Timer.ID)
	assert.Equal(t, "ground.readback_overdue", inputs[0].Timer.Kind)
	assert.Equal(t, "CYOW_GND", inputs[0].Station.ID)
	assert.NoError(t, inputs[0].Validate())
	assert.Empty(t, held.standing(), "a fired timer is finished with")
}

// Firing twice is what a console dying between the input and the cleanup looks
// like, and the controller runtime deduplicates it by event ID.
func TestFiringTheSameTimerTwiceProducesTheSameEventID(t *testing.T) {
	worker, out, held, _ := console(t)
	deadline := flying.Add(-time.Second)
	require.NoError(t, held.Schedule(context.Background(), activation.Timer{
		FlightID: "flight-a", Role: contract.RoleGround,
		ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: deadline,
	}))

	require.NoError(t, worker.FireDue(context.Background()))
	require.NoError(t, held.Schedule(context.Background(), activation.Timer{
		FlightID: "flight-a", Role: contract.RoleGround,
		ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: deadline,
	}))
	require.NoError(t, worker.FireDue(context.Background()))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 2)
	assert.Equal(t, inputs[0].EventID, inputs[1].EventID)
}

// A deadline for a flight that is gone is dropped.
func TestATimerForAFlightThatIsGoneIsDroppedRatherThanFired(t *testing.T) {
	worker, out, held, _ := console(t)
	require.NoError(t, held.Schedule(context.Background(), activation.Timer{
		FlightID: "flight-gone", Role: contract.RoleGround,
		ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying.Add(-time.Second),
	}))

	require.NoError(t, worker.FireDue(context.Background()))
	assert.Empty(t, out.inputs(t, contract.RoleGround))
	assert.Empty(t, held.standing())
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func telemetry(at time.Time) []event.Delivery {
	report := gateway.TelemetryReport{
		FlightID:   "flight-a",
		ObservedAt: at,
	}
	envelope, _ := event.New("telemetry-"+at.Format(time.RFC3339Nano),
		event.TypePluginTelemetry, at, report)
	return []event.Delivery{{EntryID: "1-0", Event: envelope}}
}

// byField is a published-position directory that answers per airport, so the
// field a departure left can publish a departure position while the field it is
// flying over does not.
type byField struct {
	published map[string]map[contract.Role]contract.StationView
	// several is a facility publishing more than one position for a role.
	several  map[string]map[contract.Role][]contract.StationView
	airspace contract.StationView
	owned    bool
}

// Resolve answers the way routing.Directory does: the position the aircraft is
// tuned to where this facility publishes several for the role, and the first
// published otherwise. Because of that fallback, a station that is found is not
// always one the aircraft can hear.
func (b *byField) Resolve(_ context.Context, facility string, role contract.Role, tunedTo contract.FrequencyHz) (contract.StationView, bool, error) {
	for _, station := range b.several[facility][role] {
		if tunedTo != 0 && station.FrequencyHz == tunedTo {
			return station, true, nil
		}
	}
	if several := b.several[facility][role]; len(several) > 0 {
		return several[0], true, nil
	}
	station, found := b.published[facility][role]
	return station, found, nil
}

func (b *byField) Controller(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
	return b.airspace, b.owned, nil
}

func (b *byField) At(_ context.Context, facility string) ([]contract.StationView, error) {
	var out []contract.StationView
	for _, station := range b.published[facility] {
		out = append(out, station)
	}
	for _, several := range b.several[facility] {
		out = append(out, several...)
	}
	return out, nil
}

func (b *byField) Covering(context.Context, float64, float64, float64) ([]contract.StationView, error) {
	return nil, nil
}

func (b *byField) EnroutePosition(context.Context, string, contract.FrequencyHz) (contract.StationView, bool, error) {
	return contract.StationView{}, false, nil
}

// Reaches puts the aircraft within reach of every position published here.
func (b *byField) Reaches(ctx context.Context, stationID string, channel contract.FrequencyHz, _ contract.AircraftState) (contract.StationView, bool, error) {
	published, err := b.At(ctx, contract.StationFacility(stationID))
	for _, station := range published {
		if station.ID == stationID && station.FrequencyHz == channel {
			return station, true, nil
		}
	}
	return contract.StationView{}, false, err
}

// A role that has committed an outcome for a flight keeps hearing about it from
// the field it was working then. The nearest airport may publish no departure
// position and the airspace may belong to a centre, and Departure must still be
// told that the aircraft has left its airspace so that it can hand it on.
func TestARoleKeepsHearingAboutAnAircraftThatHasFlownOffItsField(t *testing.T) {
	gone := flight.Record{
		ID: "flight-a", Callsign: "TEST123",
		// The nearest airport is a strip under the departure track that staffs
		// nobody.
		AirportID:         "XC0004",
		ActiveFrequencyHz: departureChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{
			LatitudeDeg: 45.17, LongitudeDeg: -75.73, AltitudeFtMSL: 11267,
		},
	}
	published := byField{
		published: map[string]map[contract.Role]contract.StationView{
			"CYOW": {contract.RoleDeparture: {
				ID: "CYOW_DEP", Facility: "CYOW", Name: "OTTAWA DEPARTURE",
				Role: contract.RoleDeparture, FrequencyHz: departureChannel,
			}},
		},
		// The sky it is in belongs to the centre, which is what Departure needs
		// to be told.
		airspace: contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		},
		owned: true,
	}

	worker, out, _, noted := overflight(t, published, gone)
	noted.worked("flight-a", contract.RoleDeparture, "CYOW")
	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))

	inputs := out.inputs(t, contract.RoleDeparture)
	require.Len(t, inputs, 1, "the position working this aircraft was told nothing")
	assert.Equal(t, contract.InputWorldChanged, inputs[0].Kind)
	assert.Equal(t, "CYOW_DEP", inputs[0].Station.ID,
		"and it is told as the position it has been working from")
	assert.NoError(t, inputs[0].Validate())
}

// A role that never worked this flight still hears nothing. The fallback is
// only for roles with state.
func TestARoleThatNeverWorkedTheFlightStillHearsNothing(t *testing.T) {
	worker, out, _, noted := console(t)
	noted.worked("flight-a", contract.RoleGround, "CYOW")

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))
	assert.Empty(t, out.inputs(t, contract.RoleDeparture))
}

// The frequency the aircraft is on reaches the station lookup. Without it, a
// field publishing several positions for one role resolves to the first
// published, and the role cannot transmit to a pilot tuned to any other.
func TestAStationIsResolvedWithTheFrequencyTheAircraftIsOn(t *testing.T) {
	asked := map[contract.Role]contract.FrequencyHz{}
	worker, out, _, _ := consoleWith(t, stations{
		published: map[contract.Role]contract.StationView{
			contract.RoleGround: {ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			contract.RoleTower:  {ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		},
		asked: asked,
	})

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
		outcome(contract.RoleTower, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "tower.crossing_approved", From: contract.RoleTower, To: contract.RoleGround,
			Payload: []byte(`{"runway":"15L"}`),
		}}})))

	require.Len(t, out.inputs(t, contract.RoleGround), 1, "the approval reached Ground")
	assert.Equal(t, groundChannel, asked[contract.RoleGround],
		"resolved with the frequency the aircraft is tuned to, not with nothing")
}

// The nearest airport of a climbing aircraft may publish the same role on a
// channel the aircraft is not on. The station must be the one it is tuned to,
// or the role could not address it.
func TestAStationIsNotTakenFromAFieldTheAircraftIsMerelyOverflying(t *testing.T) {
	overflying := byField{published: map[string]map[contract.Role]contract.StationView{
		// Where the aircraft came from, on the frequency it is on.
		"CYYZ": {contract.RoleDeparture: {
			ID: "CYYZ_DEP", Facility: "CYYZ", Role: contract.RoleDeparture,
			FrequencyHz: departureChannel,
		}},
		// The field underneath, publishing the same role on its own number.
		"CYOO": {contract.RoleDeparture: {
			ID: "CYOO_DEP", Facility: "CYOO", Role: contract.RoleDeparture,
			FrequencyHz: 133400000,
		}},
	}}
	east := flight.Record{
		ID: "flight-a", Callsign: "AC21", AirportID: "CYOO",
		ActiveFrequencyHz: departureChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{
			LatitudeDeg: 44.0176, LongitudeDeg: -78.5416, AltitudeFtMSL: 25933,
		},
	}
	input := towerHandsToDeparture(t, overflying, east)
	assert.Equal(t, "CYYZ_DEP", input.Station.ID,
		"the position working the aircraft, not the one it is flying over")
	assert.Equal(t, departureChannel, input.Station.FrequencyHz)
	assert.True(t, input.OnFrequency(),
		"which is the whole point: a role stationed elsewhere cannot speak at all")
}

// A role's first activation has no history, so the field the aircraft is at is
// still the answer on the ground, whether or not it has reported a frequency.
func TestAStationStillComesFromTheFieldWhenNoRoleHasWorkedTheFlight(t *testing.T) {
	atTheField := byField{published: map[string]map[contract.Role]contract.StationView{
		"CYOW": {contract.RoleGround: {
			ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround,
			FrequencyHz: groundChannel,
		}},
	}}
	for name, tuned := range map[string]contract.FrequencyHz{
		"tuned to the field": groundChannel, "no frequency reported": 0,
	} {
		t.Run(name, func(t *testing.T) {
			parked := flight.Record{
				ID: "flight-a", Callsign: "TEST123", AirportID: "CYOW",
				ActiveFrequencyHz: tuned, ObservedAt: flying,
				Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true},
			}
			worker, out, _, _ := overflight(t, atTheField, parked)

			require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
				outcome(contract.RoleTower, contract.Outcome{Coordination: []contract.CoordinationEffect{{
					Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleGround,
				}}})))

			inputs := out.inputs(t, contract.RoleGround)
			require.Len(t, inputs, 1)
			assert.Equal(t, "CYOW_GND", inputs[0].Station.ID)
		})
	}
}

// Without a reported frequency there is nothing for the radio to decide
// between, and airborne the field underneath is not where the aircraft is
// talking. It stays with the position that has been working it.
func TestAFlightWithNoReportedFrequencyStaysWithWhoeverWorksIt(t *testing.T) {
	both := byField{published: map[string]map[contract.Role]contract.StationView{
		"CYYZ": {contract.RoleDeparture: {
			ID: "CYYZ_DEP", Facility: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: departureChannel,
		}},
		"CYOO": {contract.RoleDeparture: {
			ID: "CYOO_DEP", Facility: "CYOO", Role: contract.RoleDeparture, FrequencyHz: 133400000,
		}},
	}}
	silent := flight.Record{
		ID: "flight-a", Callsign: "AC21", AirportID: "CYOO", ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 44.0176, LongitudeDeg: -78.5416, AltitudeFtMSL: 25933},
	}
	input := towerHandsToDeparture(t, both, silent)
	assert.Equal(t, "CYYZ_DEP", input.Station.ID, "not the field underneath")
}

// towerHandsToDeparture is what Departure is given when Tower hands it a flight
// that Toronto's Departure has been working.
func towerHandsToDeparture(t *testing.T, published byField, record flight.Record) contract.Input {
	t.Helper()
	worker, out, _, noted := overflight(t, published, record)
	require.NoError(t, noted.Note(context.Background(), record.ID, contract.RoleDeparture, "CYYZ", ""))

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
		outcome(contract.RoleTower, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleDeparture,
		}}})))

	inputs := out.inputs(t, contract.RoleDeparture)
	require.Len(t, inputs, 1)
	return inputs[0]
}

// overflight is a console with a per-field position directory and one flight
// wherever the case needs it.
func overflight(t *testing.T, published byField, record flight.Record) (*activation.Worker, *streams, *timers, *interest) {
	t.Helper()
	out, held, noted := newStreams(), newTimers(), newInterest()
	worker, err := activation.NewWorker(
		flights{record.ID: record}, &published, pictures{}, held, noted, out,
		activation.WorkerConfig{
			Consumer: "console-a", WorldInterval: 2 * time.Second,
			Now: func() time.Time { return flying },
		}, quiet())
	require.NoError(t, err)
	return worker, out, held, noted
}

// A handoff is delivered even when the next controller cannot be placed, for
// example inside a terminal area where no Center position resolves. It asks
// nothing of the receiver; it tells them.
func TestAHandoffReachesARoleThatCannotBePlaced(t *testing.T) {
	// The sky over the aircraft is the terminal's, and the field publishes no
	// Center: nothing places the next controller.
	worker, out, _, _ := consoleWith(t, stations{
		published: map[contract.Role]contract.StationView{
			contract.RoleDeparture: {ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: 128175000},
		},
		airspace: contract.StationView{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 135150000},
		owned:    true,
	})

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-departure",
		outcome(contract.RoleDeparture, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter,
		}}})))

	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1)
	require.NotNil(t, inputs[0].Coordination)
	assert.Equal(t, "departure.handoff", inputs[0].Coordination.Kind)
	assert.NoError(t, inputs[0].Validate())
}

// A centre is placed by its airspace, not by the airport the aircraft is
// passing over, which may list a centre position on another channel.
func TestACentreIsPlacedByItsAirspaceNotTheNearestAirport(t *testing.T) {
	worker, out, _, _ := consoleWith(t, stations{published: map[contract.Role]contract.StationView{
		contract.RoleDeparture: {ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: 128175000},
		// The airport's own listing of a centre position, on another channel.
		contract.RoleCenter: {ID: "CYOW_CTR_LISTED", Facility: "CYOW", Role: contract.RoleCenter, FrequencyHz: 132650000},
	}})

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-departure",
		outcome(contract.RoleDeparture, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter,
		}}})))

	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CZUL_CTR", inputs[0].Station.ID, "the centre whose sky the aircraft is in")
}

// A handoff tells routing which of two roles sharing a channel the pilot was
// sent to: LaGuardia's 120.4 is Departure to a departure Tower handed over
// and Approach to an arrival a centre did. A coordination that is not a
// handoff sends nobody anywhere.
func TestAHandoffRecordsTheRoleThePilotWasSentTo(t *testing.T) {
	worker, _, _, noted := console(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "ground.crossing_request", From: contract.RoleGround, To: contract.RoleTower,
		}}})))
	assert.Empty(t, noted.handed)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
		}}})))
	assert.Equal(t, map[string]contract.Role{"flight-a": contract.RoleTower}, noted.handed)
}

// A handoff reaches the position it named, even when the nearest airport
// publishes no such role and the sky over the aircraft answers another
// facility's.
func TestAHandoffReachesThePositionItNamed(t *testing.T) {
	final := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "CPK7",
		ActiveFrequencyHz: 135150000, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.38, LongitudeDeg: -75.48, AltitudeFtMSL: 2000},
	}}
	published := byField{
		published: map[string]map[contract.Role]contract.StationView{
			"CYOW": {contract.RoleTower: {
				ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel,
			}},
		},
		airspace: contract.StationView{ID: "KRDU_TWR_2", Facility: "KRDU", Role: contract.RoleTower, FrequencyHz: towerChannel},
		owned:    true,
	}
	out, held, noted := newStreams(), newTimers(), newInterest()
	worker, err := activation.NewWorker(final, &published, pictures{}, held, noted, out,
		activation.WorkerConfig{Consumer: "console-a", Now: func() time.Time { return flying }},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	handed := outcome(contract.RoleApproach, contract.Outcome{Coordination: []contract.CoordinationEffect{{
		Kind: "approach.handoff", From: contract.RoleApproach, To: contract.RoleTower, StationID: "CYOW_TWR",
	}}})
	var payload atcruntime.OutcomeEvent
	require.NoError(t, json.Unmarshal(handed.Event.Payload, &payload))
	payload.Facility = "CYOW"
	handed.Event, err = event.New("turn-1:outcome", event.TypeControllerOutcome, flying, payload)
	require.NoError(t, err)
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-approach", handed))

	inputs := out.inputs(t, contract.RoleTower)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CYOW_TWR", inputs[0].Station.ID)
	assert.NoError(t, inputs[0].Validate())
}

// A handoff reaches the named position at its own field, even when the nearest
// airport publishes a position of the same role.
func TestAHandoffReachesTheNamedPositionAtItsOwnField(t *testing.T) {
	inbound := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "RKRN",
		ActiveFrequencyHz: 119750000, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 37.37, LongitudeDeg: 127.42, AltitudeFtMSL: 22500},
	}}
	published := byField{
		published: map[string]map[contract.Role]contract.StationView{
			"RKSI": {contract.RoleApproach: {
				ID: "RKSI_APP_2", Facility: "RKSI", Role: contract.RoleApproach, FrequencyHz: 119750000,
			}},
			"RKRN": {contract.RoleApproach: {
				ID: "RKRN_APP", Facility: "RKRN", Role: contract.RoleApproach, FrequencyHz: 122100000,
			}},
		},
		airspace: contract.StationView{ID: "RKRR_CTR", Facility: "RKRR", Role: contract.RoleCenter, FrequencyHz: centreChannel},
		owned:    true,
	}
	out, held, noted := newStreams(), newTimers(), newInterest()
	worker, err := activation.NewWorker(inbound, &published, pictures{}, held, noted, out,
		activation.WorkerConfig{Consumer: "console-a", Now: func() time.Time { return flying }},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	handed := outcome(contract.RoleCenter, contract.Outcome{Coordination: []contract.CoordinationEffect{{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleApproach, StationID: "RKSI_APP_2",
	}}})
	var payload atcruntime.OutcomeEvent
	require.NoError(t, json.Unmarshal(handed.Event.Payload, &payload))
	payload.Facility = "RKRR"
	handed.Event, err = event.New("turn-1:outcome", event.TypeControllerOutcome, flying, payload)
	require.NoError(t, err)
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-center", handed))

	inputs := out.inputs(t, contract.RoleApproach)
	require.Len(t, inputs, 1)
	assert.Equal(t, "RKSI_APP_2", inputs[0].Station.ID, "Incheon's, not Wonju's")
}

// A satellite listing the terminal's channel does not take the aircraft from
// the terminal working it.
func TestTheFacilityWorkingTheAircraftBeatsASatelliteOnTheSameChannel(t *testing.T) {
	climbing := flight.Record{
		ID: "flight-a", Callsign: "TEST123", AirportID: "CYRP",
		ActiveFrequencyHz: departureChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -76.02, AltitudeFtMSL: 6756},
	}
	published := byField{
		published: map[string]map[contract.Role]contract.StationView{
			"CYOW": {contract.RoleDeparture: {ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel}},
			"CYRP": {contract.RoleDeparture: {ID: "CYRP_DEP", Facility: "CYRP", Role: contract.RoleDeparture, FrequencyHz: departureChannel}},
		},
		airspace: contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Role: contract.RoleCenter, FrequencyHz: centreChannel},
		owned:    true,
	}
	worker, out, _, noted := overflight(t, published, climbing)
	noted.worked("flight-a", contract.RoleDeparture, "CYOW")
	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))

	inputs := out.inputs(t, contract.RoleDeparture)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CYOW_DEP", inputs[0].Station.ID)
}

// Custody comes before geography: the approach position working the arrival
// keeps it, although the airport underneath publishes one of its own.
func TestCustodyBeatsTheAirportUnderneath(t *testing.T) {
	published := byField{published: map[string]map[contract.Role]contract.StationView{
		"RKSI": {contract.RoleApproach: {
			ID: "RKSI_APP_2", Facility: "RKSI", Role: contract.RoleApproach, FrequencyHz: 119750000,
		}},
		"RKRN": {contract.RoleApproach: {
			ID: "RKRN_APP", Facility: "RKRN", Role: contract.RoleApproach, FrequencyHz: 122100000,
		}},
	}}
	inbound := flight.Record{
		ID: "flight-a", Callsign: "AC21", AirportID: "RKRN", ObservedAt: flying,
		ActiveFrequencyHz: 122100000,
		Ownship:           contract.AircraftState{LatitudeDeg: 37.37, LongitudeDeg: 127.42, AltitudeFtMSL: 12000},
	}
	worker, out, _, noted := overflight(t, published, inbound)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleApproach, "", "RKSI_APP_2"))

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
		outcome(contract.RoleTower, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "tower.runway_status", From: contract.RoleTower, To: contract.RoleApproach,
		}}})))

	inputs := out.inputs(t, contract.RoleApproach)
	require.Len(t, inputs, 1)
	assert.Equal(t, "RKSI_APP_2", inputs[0].Station.ID,
		"the position working it, though Wonju is underneath and on the radio")
}

// An instruction that needs a readback is waited for by the role that said it,
// a "say again" keeps the wait, and the role taking the pilot's turn without a
// word, which is a readback it accepted, ends it.
func TestAnInstructionIsWaitedForUntilItsRoleTakesTheReadback(t *testing.T) {
	worker, _, _, noted := console(t)
	ctx := context.Background()
	taxi := &contract.Transmission{Role: contract.RoleGround, Text: "taxi", FrequencyHz: 118100000, RequiresReadback: true}
	require.NoError(t, worker.Outcome(ctx, "controller-outcome-ground",
		outcomeOf(contract.RoleGround, "turn-1:transcript", contract.Outcome{Transmission: taxi})))
	assert.Equal(t, contract.RoleGround, noted.awaiting["flight-a"])

	again := &contract.Transmission{Role: contract.RoleGround, Text: "say again", FrequencyHz: 118100000}
	require.NoError(t, worker.Outcome(ctx, "controller-outcome-ground",
		outcomeOf(contract.RoleGround, "turn-2:transcript", contract.Outcome{Transmission: again})))
	assert.Equal(t, contract.RoleGround, noted.awaiting["flight-a"], "still waiting")

	require.NoError(t, worker.Outcome(ctx, "controller-outcome-tower",
		outcomeOf(contract.RoleTower, "turn-3:transcript", contract.Outcome{NoActionReason: "nothing"})))
	assert.Equal(t, contract.RoleGround, noted.awaiting["flight-a"], "another seat's silence is not the readback")

	require.NoError(t, worker.Outcome(ctx, "controller-outcome-ground",
		outcomeOf(contract.RoleGround, "turn-4:transcript", contract.Outcome{NoActionReason: "readback_correct"})))
	_, waiting := noted.awaiting["flight-a"]
	assert.False(t, waiting)
}
