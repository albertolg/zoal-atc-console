package panel_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

type tiles struct {
	streams   *redisstore.Streams
	projector *panel.Projector
}

func newTiles(t *testing.T) *tiles {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	streams := redisstore.NewStreams(client)
	flights := flight.New(redisstore.NewFlightStore(client, 0), &heldBy{}, flight.FlightsConfig{})
	projector, err := panel.NewProjector(flights, streams,
		panel.ProjectorConfig{Consumer: "test"}, quiet())
	require.NoError(t, err)
	return &tiles{streams: streams, projector: projector}
}

type heldBy struct{}

func (*heldBy) Holder(context.Context, string) (string, uint64, bool) {
	return "console-a", 1, true
}

// report runs one position report through the projector and returns every
// panel event it produced, by name.
func (f *tiles) report(t *testing.T, state *wire.TelemetrySnapshot) map[string]json.RawMessage {
	t.Helper()
	envelope, err := event.New("telemetry-1", event.TypePluginTelemetry, time.Now().UTC(),
		gateway.TelemetryReport{
			FlightID:   "flight-1",
			ObservedAt: time.Now().UTC(), State: state,
		})
	require.NoError(t, err)
	require.NoError(t, f.projector.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))

	entries, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 20)
	require.NoError(t, err)
	out := map[string]json.RawMessage{}
	for _, entry := range entries {
		var egress gateway.Egress
		require.NoError(t, json.Unmarshal(entry.Event.Payload, &egress))
		frame, err := wire.DecodeToAircraft(egress.Frame)
		require.NoError(t, err)
		pushed, ok := frame.(*wire.GUIEvent)
		require.True(t, ok, "expected a gui_event, got %T", frame)
		out[pushed.Event] = pushed.Payload
	}
	return out
}

// The panel is fed by push and never polls, so a tile nothing is pushed at
// shows a dash for the whole flight however much the console knows.
func TestTheAircraftsOwnNumbersReachItsPanel(t *testing.T) {
	f := newTiles(t)

	pushed := f.report(t, &wire.TelemetrySnapshot{
		COM1FreqMHz: 121.8, COM1StandbyMHz: 118.3, ActiveCOM: 1,
		AltitudeFtMSL: 13, GroundspeedKts: 12, HeadingTrueDeg: 90,
		OnGround: true, AirportID: "KSFO", TrafficStatus: wire.TrafficKnownEmpty,
	})

	require.Contains(t, pushed, panel.TelemetryEvent)
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"frequencyMhz":121.8`)
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"standbyMhz":118.3`)
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"onGround":true`)
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"airport":"KSFO"`)
	require.Contains(t, pushed, panel.FacilityEvent)
}

// The radio the pilot is transmitting on is the one the panel labels COM1,
// whichever box it is.
func TestTheActiveRadioIsTheOneShown(t *testing.T) {
	f := newTiles(t)

	pushed := f.report(t, &wire.TelemetrySnapshot{
		COM1FreqMHz: 121.8, COM2FreqMHz: 133.4, ActiveCOM: 2,
	})
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"frequencyMhz":133.4`)
}

// A feed that did not resolve is not an empty sky. The page shows a count only
// for "current", so carrying the word through is what keeps the panel from
// saying there is nobody there when it simply cannot see.
func TestAnUnavailableFeedIsNotReportedAsClear(t *testing.T) {
	f := newTiles(t)

	pushed := f.report(t, &wire.TelemetrySnapshot{TrafficStatus: wire.TrafficUnavailable})
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"surveillance":"unavailable"`)

	seen := newTiles(t)
	pushed = seen.report(t, &wire.TelemetrySnapshot{TrafficStatus: wire.TrafficKnownEmpty})
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"surveillance":"current"`,
		"an empty sky the client can see is a count of zero, not a word")
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"trafficCount":0`)
}

// Tiles are rate limited per flight. The gateway throttles what reaches the
// stream; this bounds what reaches a browser drawing inside a frame budget.
func TestTilesAreNotRedrawnForEveryReport(t *testing.T) {
	f := newTiles(t)
	state := &wire.TelemetrySnapshot{COM1FreqMHz: 121.8, ActiveCOM: 1}

	f.report(t, state)
	before, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 50)
	require.NoError(t, err)

	f.report(t, state)
	after, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 50)
	require.NoError(t, err)
	assert.Equal(t, len(before), len(after), "the second report inside the interval drew nothing")
}
