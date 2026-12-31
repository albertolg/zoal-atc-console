package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

const (
	// startedWithin bounds every wait for a running fleet: several of its
	// one-second ticks, on a loaded machine.
	startedWithin = 20 * time.Second
	startedLook   = 20 * time.Millisecond

	// startedDelivery is WEST's clearance delivery, where a departure boarded
	// there is tuned.
	startedDelivery contract.FrequencyHz = 121_300_000
)

// startedLog is a log a test reads while the fleet writes it.
type startedLog struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *startedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

// says is whether one line holds every part.
func (l *startedLog) says(parts ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for line := range strings.Lines(l.text.String()) {
		if !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(line, part) }) {
			return true
		}
	}
	return false
}

// startedLeases is the gateway's flight lease, failing on demand.
type startedLeases struct {
	gateway.Ownership
	claiming, releasing atomic.Pointer[error]
}

func (l *startedLeases) Claim(ctx context.Context, flightID string) (gateway.Lease, error) {
	if err := l.claiming.Load(); err != nil {
		return gateway.Lease{}, *err
	}
	return l.Ownership.Claim(ctx, flightID)
}

func (l *startedLeases) Release(ctx context.Context, lease gateway.Lease) error {
	if err := l.releasing.Load(); err != nil {
		return *err
	}
	return l.Ownership.Release(ctx, lease)
}

// startedOutage is a Redis that does not answer about one key.
type startedOutage struct {
	key atomic.Pointer[string]
}

var errStartedOutage = errors.New("redis did not answer")

func (o *startedOutage) DialHook(next redisgo.DialHook) redisgo.DialHook { return next }

func (o *startedOutage) ProcessHook(next redisgo.ProcessHook) redisgo.ProcessHook {
	return func(ctx context.Context, cmd redisgo.Cmder) error {
		if key := o.key.Load(); key != nil && slices.Contains(cmd.Args(), any(*key)) {
			cmd.SetErr(errStartedOutage)
			return errStartedOutage
		}
		return next(ctx, cmd)
	}
}

func (o *startedOutage) ProcessPipelineHook(next redisgo.ProcessPipelineHook) redisgo.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redisgo.Cmder) error {
		key := o.key.Load()
		if key == nil || !slices.ContainsFunc(cmds, func(cmd redisgo.Cmder) bool { return slices.Contains(cmd.Args(), any(*key)) }) {
			return next(ctx, cmds)
		}
		for _, cmd := range cmds {
			cmd.SetErr(errStartedOutage)
		}
		return errStartedOutage
	}
}

// startedRig is one console's fleet, started as the console starts it.
type startedRig struct {
	*Fleet
	streams *redisstore.Streams
	leases  *startedLeases
	log     *startedLog
}

// startedConfig is what a console hands the fleet, over the world of the
// fleet's tests. It runs nothing until a test says how.
func startedConfig(t *testing.T, client *redisstore.Client, data published, console string) Config {
	t.Helper()
	own, err := redisstore.NewOwnershipStore(client, console, 0)
	require.NoError(t, err)
	streams := redisstore.NewStreams(client)
	flights := flight.New(redisstore.NewFlightStore(client, 0), own, flight.FlightsConfig{})
	calls, err := transmission.NewCalls(flights, streams, transmission.CallsConfig{Consumer: console}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return Config{Shared: client, Streams: streams, Dataset: data.dataset, Directory: data.directory,
		Ownership: &startedLeases{Ownership: own}, Flights: flights, Calls: calls,
		Hearings: redisstore.NewHearingStore(client), Consumer: console,
		Run: func(string, func(context.Context) error) {}}
}

// startedFleet starts a console's fleet and runs it until the test ends, when
// every component has returned before the Redis client closes.
func startedFleet(t *testing.T, cfg Config) *startedRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	t.Cleanup(func() {
		cancel()
		running.Wait()
	})
	cfg.Run = func(name string, component func(context.Context) error) {
		running.Go(func() { assert.NoError(t, component(ctx), name) })
	}
	rig := &startedRig{streams: cfg.Streams, leases: cfg.Ownership.(*startedLeases), log: &startedLog{}}
	flying, err := Start(ctx, cfg, slog.New(slog.NewTextHandler(rig.log, nil)))
	require.NoError(t, err)
	rig.Fleet = flying
	return rig
}

// holds waits until this console flies the fleet.
func (r *startedRig) holds(t *testing.T) {
	t.Helper()
	require.Eventually(t, r.Operator.roster.Holding, startedWithin, startedLook, "the console flies the fleet")
}

// startedQuickPilots has every pilot make a call the moment it is due. It
// changes what every pilot in the process reads, so a test that calls it is
// never run in parallel.
func startedQuickPilots(t *testing.T) {
	t.Helper()
	shortest, longest := aipilot.DwellMin, aipilot.DwellMax
	t.Cleanup(func() { aipilot.DwellMin, aipilot.DwellMax = shortest, longest })
	aipilot.DwellMin, aipilot.DwellMax = 0, time.Millisecond
}

// startedRealPilot is a pilot at WEST in an aircraft of their own, listening
// on a channel. Their last report is dated a minute ahead, so they stay
// believed there for the whole of a test that sends no more.
func startedRealPilot(t *testing.T, client *redisstore.Client, channel contract.FrequencyHz) string {
	t.Helper()
	const id = "real-pilot"
	own, err := redisstore.NewOwnershipStore(client, "their-gateway", time.Minute)
	require.NoError(t, err)
	lease, err := own.Claim(t.Context(), id)
	require.NoError(t, err)
	store := redisstore.NewFlightStore(client, 0)
	require.NoError(t, store.Opened(t.Context(), id, "installation", lease.Epoch, time.Now()))
	require.NoError(t, store.Observe(t.Context(), flight.Observation{FlightID: id, Callsign: "CGABC", AircraftType: "C172",
		ActiveFrequencyHz: channel, AirportID: "WEST", ObservedAt: time.Now().Add(time.Minute),
		Ownship: contract.AircraftState{LatitudeDeg: 45.002, LongitudeDeg: -75.008, OnGround: true}}))
	return id
}

// startedExpecting shows an aircraft a menu that expects one call of it.
func startedExpecting(t *testing.T, streams *redisstore.Streams, flightID, sentence string) {
	t.Helper()
	body, err := json.Marshal(panel.PilotMenu{FrequencyHz: startedDelivery, Role: contract.RoleDelivery, Station: "WEST_DEL",
		Revision: 1, Items: []panel.PilotMenuItem{{Key: "request_clearance", Label: "Clearance", Sentence: sentence, Expected: true}}})
	require.NoError(t, err)
	shown, err := gateway.NewEgressEnvelope(flightID+":menu", time.Now(), flightID, 0, wire.NewGUIEvent(panel.MenuEvent, body))
	require.NoError(t, err)
	_, err = streams.Publish(t.Context(), gateway.EgressStream(flightID), shown)
	require.NoError(t, err)
}

// startedCall waits for the call an aircraft makes to a controller.
func startedCall(t *testing.T, streams *redisstore.Streams, flightID string) gateway.PanelRequest {
	t.Helper()
	require.NoError(t, streams.EnsureGroup(t.Context(), gateway.PanelStream, "test"))
	var call gateway.PanelRequest
	require.Eventually(t, func() bool {
		deliveries, err := streams.ReadNew(t.Context(), gateway.PanelStream, "test", "t", 16, startedLook)
		if err != nil {
			return false
		}
		for _, d := range deliveries {
			var request gateway.PanelRequest
			if json.Unmarshal(d.Event.Payload, &request) == nil && request.Action == panel.ActionPilotCall && request.FlightID == flightID {
				call = request
				return true
			}
		}
		return false
	}, startedWithin, startedLook, "the pilot calls")
	return call
}

// A fleet is refused whole when the console forgot something it needs, before
// any of it is running.
func TestAFleetMissingSomethingItNeedsIsRefusedBeforeAnythingRuns(t *testing.T) {
	client := worldRedis(t)
	complete := startedConfig(t, client, worldData(t, client), "console-a")
	for name, forget := range map[string]func(*Config){
		"shared state":          func(c *Config) { c.Shared = nil },
		"streams":               func(c *Config) { c.Streams = nil },
		"the dataset":           func(c *Config) { c.Dataset = nil },
		"a directory":           func(c *Config) { c.Directory = nil },
		"the lease":             func(c *Config) { c.Ownership = nil },
		"flights":               func(c *Config) { c.Flights = nil },
		"calls":                 func(c *Config) { c.Calls = nil },
		"a way to run":          func(c *Config) { c.Run = nil },
		"nothing but its needs": nil,
	} {
		t.Run(name, func(t *testing.T) {
			cfg, ran := complete, 0
			cfg.Run = func(string, func(context.Context) error) { ran++ }
			if forget == nil {
				flying, err := Start(t.Context(), cfg, nil)
				require.NoError(t, err, "hearings, a field, a timetable and a logger are optional")
				assert.NotNil(t, flying.Operator)
				assert.Positive(t, ran)
				return
			}
			forget(&cfg)
			flying, err := Start(t.Context(), cfg, nil)
			require.ErrorContains(t, err, name)
			assert.Nil(t, flying)
			assert.Zero(t, ran)
		})
	}
}

// The fleet's lease says which console holds it, so a console with no name
// cannot hold one.
func TestAFleetOnAConsoleWithNoNameIsRefused(t *testing.T) {
	client := worldRedis(t)
	cfg := startedConfig(t, client, worldData(t, client), "console-a")
	cfg.Consumer = " "
	_, err := Start(t.Context(), cfg, nil)
	require.ErrorContains(t, err, "console instance identifier")
}

// An hour the timetable cannot be flown at is an operator's typing mistake,
// told to them rather than flown as the wall clock's.
func TestAFleetToldAnHourThatIsNoTimeOfDayIsRefused(t *testing.T) {
	client := worldRedis(t)
	cfg := startedConfig(t, client, worldData(t, client), "console-a")
	cfg.Timetable, cfg.TimetableAt = worldTimetable(t), "half past nine"
	_, err := Start(t.Context(), cfg, nil)
	require.ErrorContains(t, err, "half past nine")
	assert.ErrorContains(t, err, "HH:MM")
}

// A fleet with a timetable flies it at the hour it was told, whatever the wall
// clock says: a departure due half an hour after that hour stands at the field
// a real pilot is at.
func TestAStartedFleetFliesTheTimetableFromTheHourItIsTold(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	cfg := startedConfig(t, client, worldData(t, client), "console-a")
	cfg.TimetableAt = "11:45"
	cfg.Timetable = worldTimetable(t,
		worldFlight{ID: 7, Callsign: "ACA451", ICAOType: "BCS3", Origin: "WEST", Destination: "EAST",
			Takeoff: 12*time.Hour + 15*time.Minute, Duration: time.Hour, CruiseFt: 21000},
		worldFlight{ID: 8, Callsign: "ACA453", ICAOType: "BCS3", Origin: "WEST", Destination: "EAST",
			Takeoff: 20 * time.Hour, Duration: time.Hour, CruiseFt: 21000})
	startedRealPilot(t, client, startedDelivery)
	rig := startedFleet(t, cfg)

	var ids []string
	require.Eventually(t, func() bool {
		var err error
		ids, err = rig.Operator.Aircraft(t.Context())
		return err == nil && len(ids) > 0
	}, startedWithin, startedLook, "the departure is at its stand")
	require.Len(t, ids, 1, "the evening's departure is not")
	id, scheduled := timetableOf(ids[0])
	require.True(t, scheduled)
	assert.Equal(t, int64(7), id)
	assert.Equal(t, startedDelivery, rig.Operator.cockpit.Tuned(ids[0]))
}

// An AI pilot's call is said to the real pilot on its channel, in a pilot's
// voice, and made to the controller only once it has been said.
func TestAStartedFleetsCallIsHeardByARealPilotBeforeItIsMade(t *testing.T) {
	startedQuickPilots(t)
	client := worldRedis(t)
	pilot := startedRealPilot(t, client, startedDelivery)
	rig := startedFleet(t, startedConfig(t, client, worldData(t, client), "console-a"))
	rig.holds(t)
	boarded, err := rig.Operator.Board(t.Context(), BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"})
	require.NoError(t, err)
	const sentence = "West Delivery, request clearance"
	startedExpecting(t, rig.streams, boarded.FlightID, sentence)

	call := startedCall(t, rig.streams, boarded.FlightID)
	assert.Equal(t, startedDelivery, call.Radio.FrequencyHz)
	require.NoError(t, rig.streams.EnsureGroup(t.Context(), gateway.EgressStream(pilot), "test"))
	heard, err := rig.streams.ReadNew(t.Context(), gateway.EgressStream(pilot), "test", "t", 16, startedLook)
	require.NoError(t, err)
	require.Len(t, heard, 1, "said once")
	var egress gateway.Egress
	require.NoError(t, json.Unmarshal(heard[0].Event.Payload, &egress))
	var reply wire.ATCReply
	require.NoError(t, json.Unmarshal(egress.Frame, &reply))
	assert.Equal(t, sentence, reply.Text)
	assert.Equal(t, wire.SpeakerPilot, reply.Speaker)
	assert.Equal(t, uint64(startedDelivery), reply.FrequencyHz)
	assert.False(t, call.At.Before(heard[0].Event.OccurredAt.Add(contract.SayingFor(sentence))), "made only once it had been said")
}

// The gap in the talk a pilot waits for is for a person listening. With a real
// pilot on a busy channel the fleet's pilot waits; with nobody but the
// console's own aircraft there it calls at once; and when the flights cannot
// be read, somebody may be listening, so it waits.
func TestAStartedFleetsPilotWaitsForAQuietChannelOnlyWhereSomebodyIsListening(t *testing.T) {
	startedQuickPilots(t)
	for _, c := range []struct {
		name                   string
		listened, unread, wait bool
	}{
		{name: "a real pilot is on the channel", listened: true, wait: true},
		{name: "nobody real is on the channel"},
		{name: "who is on the channel cannot be read", unread: true, wait: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			client := worldRedis(t)
			outage := &startedOutage{}
			client.Raw().AddHook(outage)
			if c.listened {
				startedRealPilot(t, client, startedDelivery)
			}
			rig := startedFleet(t, startedConfig(t, client, worldData(t, client), "console-a"))
			rig.holds(t)
			boarded, err := rig.Operator.Board(t.Context(), BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"})
			require.NoError(t, err)
			if c.unread {
				flights := client.Key("flights")
				outage.key.Store(&flights)
			}
			// Somebody is talking: for two seconds where the pilot should wait
			// them out, and for longer than the test where it should not.
			talking := time.Minute
			if c.wait {
				talking = 2 * time.Second
			}
			until := time.Now().Add(talking)
			require.NoError(t, redisstore.NewOccupancyStore(client).Occupy(t.Context(), startedDelivery, frequency.Site{}, "somebody", until))
			startedExpecting(t, rig.streams, boarded.FlightID, "West Delivery, request clearance")

			call := startedCall(t, rig.streams, boarded.FlightID)
			assert.Equal(t, c.wait, call.At.After(until), "called at %s, the channel busy until %s", call.At, until)
		})
	}
}

// What an ended flight held goes back: its code to the pool, and the
// clearance the spawner put up for it, but not one a controller issued. Its
// day's flying goes back only when the console flying it went, so the next
// console to look flies it again; one that left has been flown.
func TestAFlightThatEndsGivesBackWhatItHeld(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	rig := startedFleet(t, startedConfig(t, client, worldData(t, client), "console-a"))
	rig.holds(t)
	codes, strips := redisstore.NewBeaconStore(client), redisstore.NewStripStore(client)
	flown, err := redisstore.NewClaimStore(client, "traffic-flown", flownFor)
	require.NoError(t, err)
	for i, c := range []struct {
		name, reason, clearance string
		flownAgain, stays       bool
	}{
		{name: "its console stopped", reason: aipilot.ReasonConsoleStopping, clearance: ":caught-aloft", flownAgain: true},
		{name: "its console died", reason: aipilot.ReasonAbandoned, clearance: ":caught-aloft", flownAgain: true},
		{name: "it was taken away", reason: "operator", clearance: ":caught-aloft"},
		{name: "a controller had cleared it", reason: "operator", clearance: ":delivery", stays: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, id := t.Context(), fmt.Sprintf("ai:tt:%d:20261224", i+1)
			_, err := rig.Operator.board(ctx, BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"}, id)
			require.NoError(t, err)
			_, assigned, err := codes.Assign(ctx, id, "4412")
			require.NoError(t, err)
			require.True(t, assigned)
			posted, err := strips.Post(ctx, contract.Strip{FlightID: id, ClearanceID: id + c.clearance, Facility: "WEST", IssuedAt: time.Now()})
			require.NoError(t, err)
			require.True(t, posted)
			won, err := flown.Claim(ctx, id, "console-a")
			require.NoError(t, err)
			require.True(t, won)

			require.NoError(t, rig.Operator.cockpit.Leave(ctx, id, c.reason))

			_, held, err := codes.Held(ctx, id)
			require.NoError(t, err)
			assert.False(t, held, "its code is back in the pool")
			_, up, err := strips.Strip(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, c.stays, up, "its clearance on the board")
			again, err := flown.Claim(ctx, id, "console-b")
			require.NoError(t, err)
			assert.Equal(t, c.flownAgain, again, "free for another console to fly")
		})
	}
}

// A flight that ends while Redis does not answer about something it held is
// ended all the same, and the log says what was not given back.
func TestAFlightEndsThoughWhatItHeldCannotBeGivenBack(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	outage := &startedOutage{}
	client.Raw().AddHook(outage)
	rig := startedFleet(t, startedConfig(t, client, worldData(t, client), "console-a"))
	rig.holds(t)
	for i, c := range []struct{ kind, says string }{
		{"traffic-flown", "traffic flight not given back"},
		{"clearance-strip", "ai flight's clearance not taken down"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			id := fmt.Sprintf("ai:tt:%d:20261224", i+1)
			_, err := rig.Operator.board(t.Context(), BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"}, id)
			require.NoError(t, err)
			key := client.Key(c.kind, id)
			outage.key.Store(&key)
			require.NoError(t, rig.Operator.cockpit.Leave(t.Context(), id, aipilot.ReasonConsoleStopping))
			assert.False(t, rig.Operator.aboard(id))
			assert.True(t, rig.log.says(c.says, id))
		})
	}
}
