package activation_test

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

var errDown = errors.New("shared state unreachable")

// outage is the one thing a console could not reach, until it is back.
type outage struct{ of string }

func (o *outage) hits(what string) error {
	if o.of == what {
		return errDown
	}
	return nil
}

// The five things a worker reaches for, each failing while the outage is of it.

type unsureFlights struct {
	flights
	outage *outage
}

func (u *unsureFlights) Get(ctx context.Context, flightID string) (flight.Record, bool, error) {
	if err := u.outage.hits("flights"); err != nil {
		return flight.Record{}, false, err
	}
	return u.flights.Get(ctx, flightID)
}

func (u *unsureFlights) List(ctx context.Context) ([]flight.Record, error) {
	if err := u.outage.hits("flights"); err != nil {
		return nil, err
	}
	return u.flights.List(ctx)
}

type unsureStations struct {
	stations
	outage *outage
}

func (u *unsureStations) Resolve(ctx context.Context, facility string, role contract.Role, tunedTo contract.FrequencyHz) (contract.StationView, bool, error) {
	if err := u.outage.hits("stations"); err != nil {
		return contract.StationView{}, false, err
	}
	return u.stations.Resolve(ctx, facility, role, tunedTo)
}

type unsureInterest struct {
	*interest
	outage *outage
}

func (u *unsureInterest) Note(ctx context.Context, flightID string, role contract.Role, facility, stationID string) error {
	if err := u.outage.hits("interest"); err != nil {
		return err
	}
	return u.interest.Note(ctx, flightID, role, facility, stationID)
}

type unsureTimers struct {
	*timers
	outage *outage
}

func (u *unsureTimers) Schedule(ctx context.Context, timer activation.Timer) error {
	if err := u.outage.hits("timers"); err != nil {
		return err
	}
	return u.timers.Schedule(ctx, timer)
}

func (u *unsureTimers) Due(ctx context.Context, now time.Time, limit int64) ([]activation.Timer, error) {
	if err := u.outage.hits("clock"); err != nil {
		return nil, err
	}
	return u.timers.Due(ctx, now, limit)
}

type unsureStreams struct {
	*streams
	outage *outage
}

func (u *unsureStreams) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	if err := u.outage.hits("streams"); err != nil {
		return "", err
	}
	return u.streams.Publish(ctx, stream, envelope)
}

// unsure is a console at Ottawa that has lost what of names.
func unsure(t *testing.T, of string) (*activation.Worker, *outage, *streams, *timers, *interest) {
	t.Helper()
	lost := &outage{of: of}
	out, held, noted := newStreams(), newTimers(), newInterest()
	known := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "CYOW",
		ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true},
	}}
	worker, err := activation.NewWorker(
		&unsureFlights{flights: known, outage: lost},
		&unsureStations{outage: lost, stations: stations{published: map[contract.Role]contract.StationView{
			contract.RoleGround: {ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			contract.RoleTower:  {ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		}}},
		pictures{}, &unsureTimers{timers: held, outage: lost}, &unsureInterest{interest: noted, outage: lost},
		&unsureStreams{streams: out, outage: lost},
		activation.WorkerConfig{
			Consumer: "console-a", Tick: time.Millisecond, WorldInterval: 2 * time.Second,
			Now: func() time.Time { return flying },
		}, quiet())
	require.NoError(t, err)
	return worker, lost, out, held, noted
}

// A committed outcome is acknowledged once everything in it has been carried
// and not before: whatever could not be reached, the entry stays for a console
// that can, and carrying it then reaches Tower once and sets the deadline.
func TestAnOutcomeThatCouldNotBeCarriedIsKeptUntilItIs(t *testing.T) {
	for _, lost := range []string{"flights", "stations", "interest", "timers", "streams"} {
		t.Run(lost, func(t *testing.T) {
			worker, outage, out, held, _ := unsure(t, lost)
			asked := outcome(contract.RoleGround, contract.Outcome{
				Timers: []contract.TimerChange{{
					ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying.Add(20 * time.Second),
				}},
				Coordination: []contract.CoordinationEffect{{
					Kind: "ground.crossing_request", From: contract.RoleGround, To: contract.RoleTower,
				}},
			})

			require.ErrorIs(t, worker.Outcome(t.Context(), "controller-outcome-ground", asked), errDown)
			assert.Empty(t, out.acked, "left for another console")
			assert.Empty(t, out.inputs(t, contract.RoleTower))

			outage.of = ""
			require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-ground", asked))
			assert.Equal(t, []string{"1-0"}, out.acked)
			require.Len(t, out.inputs(t, contract.RoleTower), 1)
			assert.Len(t, held.standing(), 1)
		})
	}
}

// A due deadline is cleared only once the controller has been asked about it.
// If that fails it stands, and fires when it can.
func TestADeadlineNobodyCouldBeToldAboutStillStands(t *testing.T) {
	for _, lost := range []string{"flights", "streams"} {
		t.Run(lost, func(t *testing.T) {
			worker, outage, out, held, _ := unsure(t, lost)
			require.NoError(t, held.Schedule(t.Context(), activation.Timer{
				FlightID: "flight-a", Role: contract.RoleGround, ID: "tx:readback",
				Kind: "ground.readback_overdue", Deadline: flying.Add(-time.Second),
			}))

			require.ErrorIs(t, worker.FireDue(t.Context()), errDown)
			assert.Len(t, held.standing(), 1, "still owed")

			outage.of = ""
			require.NoError(t, worker.FireDue(t.Context()))
			assert.Len(t, out.inputs(t, contract.RoleGround), 1)
			assert.Empty(t, held.standing())
		})
	}
}

// Who was working a flight is forgotten only once every role has been told its
// session ended, and the event is kept until then. Nothing repeats it, and a
// role never told would hold the old flight's clearance against the next one.
func TestASessionEndNobodyHeardForgetsNothing(t *testing.T) {
	worker, outage, out, _, noted := unsure(t, "streams")
	require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleGround, "CYOW", "CYOW_GND"))

	require.ErrorIs(t, worker.Ended(t.Context(), sessionEnded("ended-1", "pilot_ended")), errDown)
	assert.Empty(t, noted.forgotten)
	assert.Empty(t, out.acked)

	outage.of = ""
	require.NoError(t, worker.Ended(t.Context(), sessionEnded("ended-1", "pilot_ended")))
	assert.Len(t, out.inputs(t, contract.RoleGround), 1)
	assert.Equal(t, []string{"flight-a"}, noted.forgotten)
	assert.Equal(t, []string{"1-0"}, out.acked)
}

// A runway change that could not be carried is kept, because nothing repeats
// it.
func TestARunwayChangeThatCouldNotBeCarriedIsKeptUntilItIs(t *testing.T) {
	for _, lost := range []string{"flights", "streams"} {
		t.Run(lost, func(t *testing.T) {
			worker, outage, out, _, noted := unsure(t, lost)
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleGround, "CYOW", ""))

			require.ErrorIs(t, worker.Turned(t.Context(), runwayChanged("CYOW")), errDown)
			assert.Empty(t, out.acked)

			outage.of = ""
			require.NoError(t, worker.Turned(t.Context(), runwayChanged("CYOW")))
			assert.Len(t, out.inputs(t, contract.RoleGround), 1)
			assert.Equal(t, []string{"1-0"}, out.acked)
		})
	}
}

// A clock that cannot read its deadlines ends the worker with the reason, so it
// is started again. Carrying on would leave a console on which no reminder ever
// fires, silently.
func TestAClockThatCannotReadItsDeadlinesStopsTheWorker(t *testing.T) {
	worker, _, _, _, _ := unsure(t, "clock")
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	assert.ErrorIs(t, worker.Run(ctx), errDown)
}

// Something that can never be carried is acknowledged and carried nowhere, on
// every stream this package reads. Retried, it would hold up everything behind
// it.
func TestWhatCanNeverBeCarriedIsLetPast(t *testing.T) {
	broken := func(kind event.Type) event.Envelope {
		return event.Envelope{ID: "broken", Type: kind, SchemaVersion: event.SchemaVersionV1,
			OccurredAt: flying, Payload: json.RawMessage(`["not", "an", "object"]`)}
	}
	of := func(kind event.Type, payload any) event.Envelope {
		envelope, err := event.New("empty", kind, flying, payload)
		require.NoError(t, err)
		return envelope
	}
	outcomes := func(worker *activation.Worker) func(context.Context, event.Delivery) error {
		return func(ctx context.Context, delivery event.Delivery) error {
			return worker.Outcome(ctx, "controller-outcome-ground", delivery)
		}
	}
	reports := func(worker *activation.Worker) func(context.Context, event.Delivery) error {
		return func(ctx context.Context, delivery event.Delivery) error {
			return worker.Reported(ctx, []event.Delivery{delivery})
		}
	}
	sessions := func(worker *activation.Worker) func(context.Context, event.Delivery) error { return worker.Ended }
	runways := func(worker *activation.Worker) func(context.Context, event.Delivery) error { return worker.Turned }

	for name, tc := range map[string]struct {
		carrier  func(*activation.Worker) func(context.Context, event.Delivery) error
		envelope event.Envelope
	}{
		"another event among outcomes":  {outcomes, of(event.TypeWeatherReported, map[string]string{})},
		"an unreadable outcome":         {outcomes, broken(event.TypeControllerOutcome)},
		"an outcome about no flight":    {outcomes, of(event.TypeControllerOutcome, atcruntime.OutcomeEvent{Role: contract.RoleGround})},
		"an outcome from no role":       {outcomes, of(event.TypeControllerOutcome, atcruntime.OutcomeEvent{FlightID: "flight-a"})},
		"another event among reports":   {reports, of(event.TypeWeatherReported, map[string]string{})},
		"an unreadable report":          {reports, broken(event.TypePluginTelemetry)},
		"a report from no flight":       {reports, of(event.TypePluginTelemetry, gateway.TelemetryReport{ObservedAt: flying})},
		"an unreadable session end":     {sessions, broken(event.TypeFlightSessionEnded)},
		"a session of no flight":        {sessions, of(event.TypeFlightSessionEnded, flight.SessionEnded{At: flying})},
		"another event among runways":   {runways, of(event.TypeWeatherReported, map[string]string{})},
		"an unreadable runway change":   {runways, broken(event.TypeFieldRunwayChanged)},
		"a runway change at no airport": {runways, of(event.TypeFieldRunwayChanged, runwayinuse.Change{At: flying})},
	} {
		t.Run(name, func(t *testing.T) {
			worker, out, _, noted := console(t)
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleTower, "CYOW", ""))

			require.NoError(t, tc.carrier(worker)(t.Context(), event.Delivery{EntryID: "7-0", Event: tc.envelope}))

			assert.Equal(t, []string{"7-0"}, out.acked)
			assert.Empty(t, out.published, "and nobody is told anything")
			assert.Equal(t, []contract.Role{contract.RoleTower}, noted.roles["flight-a"], "nor taken to be working it")
			assert.Empty(t, noted.forgotten)
		})
	}
}

// One unusable request in an outcome does not stop the others: the deadline
// beside it is set and the coordination beside it is carried.
func TestOneUnusableRequestDoesNotCostTheOthers(t *testing.T) {
	worker, out, held, _ := console(t)

	require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-ground", outcome(contract.RoleGround, contract.Outcome{
		Timers: []contract.TimerChange{
			{ID: " ", Kind: "ground.readback_overdue", Deadline: flying.Add(time.Minute)},
			{ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying.Add(time.Minute)},
		},
		Coordination: []contract.CoordinationEffect{
			{Kind: "ground.crossing_request", From: contract.RoleGround, To: "apron"},
			{Kind: "ground.crossing_request", From: contract.RoleGround, To: contract.RoleTower},
		},
	})))

	standing := held.standing()
	require.Len(t, standing, 1)
	assert.Equal(t, "tx:readback", standing[0].ID)
	inputs := out.inputs(t, contract.RoleTower)
	require.Len(t, inputs, 1)
	assert.Equal(t, "turn-1:coordination:1", inputs[0].EventID, "by its own place in the outcome")
	assert.Equal(t, []string{"1-0"}, out.acked)
}

// A report that could not be carried is not marked as carried: it is delivered
// again, and the controller hears where the aircraft is.
func TestAPositionThatCouldNotBeCarriedIsCarriedWhenItReturns(t *testing.T) {
	for _, of := range []string{"flights", "streams"} {
		t.Run(of, func(t *testing.T) {
			worker, lost, out, _, noted := unsure(t, of)
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleGround, "", ""))
			require.ErrorIs(t, worker.Reported(t.Context(), telemetry(flying)), errDown)
			assert.Empty(t, out.inputs(t, contract.RoleGround))

			lost.of = ""
			require.NoError(t, worker.Reported(t.Context(), telemetry(flying)))
			require.NoError(t, worker.Reported(t.Context(), telemetry(flying)))
			assert.Len(t, out.inputs(t, contract.RoleGround), 1, "carried, and once")
		})
	}
}
