package transmission_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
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
