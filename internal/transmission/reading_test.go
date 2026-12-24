package transmission_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A controller asks the aircraft to read a dataref it does not stream. The
// query reaches the aircraft as the client's own telemetry_query, and the
// answer comes back to the controller that asked, as its reading.
func TestAnAircraftQueryIsAskedAndItsReadingReturned(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "asked"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "asked", groundChannelMHz)

	decided, err := event.New("asked-turn:outcome", event.TypeControllerOutcome, time.Now(), atcruntime.OutcomeEvent{
		InputEventID: "asked-turn", Role: contract.RoleGround, FlightID: "asked", StationID: "KSFO_GND",
		Facility: "KSFO", StateVersion: 1,
		Outcome: contract.Outcome{NoActionReason: "asking the aircraft", Queries: []contract.AircraftQuery{
			{ID: "asked-turn:call:1", Datarefs: []string{"sim/cockpit2/autopilot/vvi_dial_fpm"}},
		}},
	})
	require.NoError(t, err)
	_, err = f.streams.Publish(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround), decided)
	require.NoError(t, err)

	var query *wire.TelemetryQuery
	deadline := time.Now().Add(20 * time.Second)
	for query == nil && time.Now().Before(deadline) {
		frame, heard := a.hear(time.Until(deadline))
		require.True(t, heard, "the aircraft was never asked")
		query, _ = frame.(*wire.TelemetryQuery)
	}
	require.NotNil(t, query)
	assert.Equal(t, []string{"sim/cockpit2/autopilot/vvi_dial_fpm"}, query.Datarefs)
	assert.Equal(t, transmission.QueryID("asked-turn:call:1"), query.QueryID)

	a.say(wire.TelemetryQueryResult{Type: wire.TypeTelemetryQueryResult, QueryID: query.QueryID,
		Values: map[string]float64{"sim/cockpit2/autopilot/vvi_dial_fpm": 1500}})
	var reading contract.Input
	require.True(t, awaitInput(t, f, contract.RoleGround, contract.InputAircraftReading, &reading))
	require.NotNil(t, reading.Reading)
	assert.Equal(t, "asked-turn:call:1", reading.Reading.ID, "the controller's own call")
	assert.InDelta(t, 1500, reading.Reading.Values["sim/cockpit2/autopilot/vvi_dial_fpm"], 1e-9)
	assert.Equal(t, "KSFO_GND", reading.Station.ID, "back to the position that asked")
}

// A question to an aircraft that is not connected is not asked, and an answer
// to a question nobody remembers asking reaches no controller. An answer that
// is remembered goes back to the call that asked for it.
func TestAReadingGoesOnlyToTheQuestionItAnswers(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	gone := tunedIn(now, "gone", airtimeChannel)
	gone.Connected = false
	queries := redisstore.NewAircraftQueryStore(sharedRedis(t))
	f, streams := tapped(t, &aFrequency{records: []flight.Record{tunedIn(now, airtimeFlight, airtimeChannel), gone}},
		func(cfg *transmission.WorkerConfig) { cfg.Queries = queries })
	asking := func(call string) contract.Outcome {
		return contract.Outcome{NoActionReason: "asking the aircraft",
			Queries: []contract.AircraftQuery{{ID: call, Datarefs: []string{"sim/fuel"}}}}
	}
	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	require.NoError(t, f.worker.Process(t.Context(), stream, decided(t, "ask-gone", "gone", now, asking("call-gone"))))
	require.NoError(t, f.worker.Process(t.Context(), stream, decided(t, "ask", airtimeFlight, now, asking("call-1"))))
	assert.Equal(t, []string{"1-0", "1-0"}, streams.acked)
	assert.Empty(t, heardBy(t, f.streams, "gone"), "nobody is there to be asked")

	reading := func(flightID, call string) event.Envelope {
		envelope, err := event.New("reading-"+call, event.TypeAircraftReading, now, gateway.AircraftReading{
			FlightID: flightID, QueryID: transmission.QueryID(call), Values: map[string]float64{"sim/fuel": 4200}})
		require.NoError(t, err)
		return envelope
	}
	unreadable := reading(airtimeFlight, "call-1")
	unreadable.Payload = json.RawMessage(`["not", "an", "object"]`)
	streams.acked = nil
	require.NoError(t, f.worker.Readings(t.Context(), []event.Delivery{
		{EntryID: "2-0", Event: reading("gone", "call-gone")}, {EntryID: "3-0", Event: reading(airtimeFlight, "never-asked")},
		{EntryID: "4-0", Event: unreadable}, {EntryID: "5-0", Event: reading(airtimeFlight, "call-1")},
	}))

	assert.Equal(t, []string{"2-0", "3-0", "4-0", "5-0"}, streams.acked)
	inputs := told(t, f.streams, airtimeFlight)
	require.Len(t, inputs, 1, "the one question that was asked")
	require.NotNil(t, inputs[0].Reading)
	assert.Equal(t, "call-1", inputs[0].Reading.ID)
	assert.InDelta(t, 4200, inputs[0].Reading.Values["sim/fuel"], 1e-9)
	assert.True(t, inputs[0].OccurredAt.Equal(f.now), "timed here where the aircraft did not say")
}

// A console with nowhere to remember a question does not ask it, and still says
// what the controller said beside it.
func TestAQuestionThatCannotBeRememberedDoesNotCostTheWords(t *testing.T) {
	f, _ := tapped(t, nil)
	outcome := saying("taxi-1", "TEST123, stand by.")
	outcome.Queries = []contract.AircraftQuery{{ID: "call-1", Datarefs: []string{"sim/fuel"}}}
	require.NoError(t, f.worker.Process(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround),
		decided(t, "taxi-1", airtimeFlight, f.now, outcome)))
	assert.Equal(t, []string{"TEST123, stand by."}, f.spoken(), "the words, and no question")
}
