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

func (*heldBy) Holders(_ context.Context, flightIDs []string) (map[string]flight.Holding, error) {
	holders := map[string]flight.Holding{}
	for _, id := range flightIDs {
		holders[id] = flight.Holding{Console: "console-a", Epoch: 1}
	}
	return holders, nil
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
	require.NoError(t, f.projector.Process(t.Context(), []event.Delivery{{EntryID: "1-0", Event: envelope}}))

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

// The panel never polls, so its tiles show only what is pushed.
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
// for "current", so the status word is carried through.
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

// lease is which flights somebody holds the socket of.
type lease map[string]bool

func (l lease) Holder(_ context.Context, flightID string) (string, uint64, bool) {
	return "console-a", 1, l[flightID]
}

func (l lease) Holders(_ context.Context, flightIDs []string) (map[string]flight.Holding, error) {
	holders := map[string]flight.Holding{}
	for _, id := range flightIDs {
		if l[id] {
			holders[id] = flight.Holding{Console: "console-a", Epoch: 1}
		}
	}
	return holders, nil
}

// The bay is the aircraft connected now, counted at most once in BayFor however
// many reports arrive, and each flight is shown the callsign it will be called
// by: the one it filed.
func TestTheBayCountsWhoIsConnectedAndNotForEveryReport(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	store, held := redisstore.NewFlightStore(f.redis, 0), lease{"flight-1": true, "flight-2": true}
	now := time.Now().UTC()
	for _, id := range []string{"flight-1", "flight-2", "flight-gone"} {
		require.NoError(t, store.Observe(t.Context(), flight.Observation{FlightID: id, Callsign: "N1", ObservedAt: now}))
	}
	flights := flight.New(store, held, flight.FlightsConfig{Filed: flight.FiledFunc(
		func(context.Context, string) (string, bool, error) { return "ACA21", true, nil })})
	projector, err := panel.NewProjector(flights, f.streams, panel.ProjectorConfig{
		Consumer: "test", Interval: time.Second, BayFor: 5 * time.Second, Now: func() time.Time { return now },
	}, quiet())
	require.NoError(t, err)
	shown := &tiles{streams: f.streams, projector: projector}

	pushed := shown.report(t, &wire.TelemetrySnapshot{})
	assert.JSONEq(t, `{"count":2}`, string(pushed[panel.FacilityEvent]))
	assert.JSONEq(t, `{"hasSession":true,"callsign":"ACA21"}`, string(pushed[panel.FlightEvent]))

	delete(held, "flight-2")
	now = now.Add(4 * time.Second)
	pushed = shown.report(t, &wire.TelemetrySnapshot{AirportID: "CYOW"})
	assert.JSONEq(t, `{"count":2}`, string(pushed[panel.FacilityEvent]), "the count is remembered")
	assert.Contains(t, string(pushed[panel.TelemetryEvent]), `"airport":"CYOW"`, "and the aircraft's own numbers are not")

	now = now.Add(time.Second)
	pushed = shown.report(t, &wire.TelemetrySnapshot{})
	assert.JSONEq(t, `{"count":1}`, string(pushed[panel.FacilityEvent]))
}

// A tile is one frame of a picture redrawn every second. One that could not be
// sent, or a report with nothing to draw, never holds up the queue.
func TestAReportThatCannotBeDrawnIsLetGo(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	stream := &failing{Streams: f.streams, refused: []string{gateway.EgressStream("flight-1")}}
	projector, err := panel.NewProjector(flight.New(redisstore.NewFlightStore(f.redis, 0), &heldBy{}, flight.FlightsConfig{}),
		stream, panel.ProjectorConfig{Consumer: "test"}, quiet())
	require.NoError(t, err)
	for id, payload := range map[string]string{
		"1-0": `{"flight_id":"flight-1","state":{}}`, "2-0": `{"flight_id":"flight-2"}`, "3-0": `[]`,
	} {
		require.NoError(t, projector.Process(t.Context(), []event.Delivery{{EntryID: id, Event: event.Envelope{
			ID: id, Type: event.TypePluginTelemetry, SchemaVersion: event.SchemaVersionV1, Payload: json.RawMessage(payload)}}}))
	}
	assert.ElementsMatch(t, []string{"1-0", "2-0", "3-0"}, stream.acked)
	assert.Empty(t, f.onStream(t, gateway.EgressStream("flight-2")), "a report with no state draws nothing")
}

// An aircraft the console flies has nobody looking at a panel, and a pilot whose
// reports have waited is shown the last of them.
func TestTilesAreDrawnForPilotsAndFromTheirNewestReport(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	stream := &failing{Streams: f.streams}
	projector, err := panel.NewProjector(flight.New(redisstore.NewFlightStore(f.redis, 0), &heldBy{}, flight.FlightsConfig{}),
		stream, panel.ProjectorConfig{Consumer: "test"}, quiet())
	require.NoError(t, err)
	now := time.Now().UTC()
	waiting := func(flightID string) []event.Delivery {
		var out []event.Delivery
		for i, id := range []string{"1-0", "2-0"} {
			envelope, err := event.New(flightID+id, event.TypePluginTelemetry, now, gateway.TelemetryReport{
				FlightID: flightID, ObservedAt: now.Add(time.Duration(i) * time.Second),
				State: &wire.TelemetrySnapshot{AltitudeFtMSL: float64(1000 * (i + 1))}})
			require.NoError(t, err)
			out = append(out, event.Delivery{EntryID: id, Event: envelope})
		}
		return out
	}
	ai := flight.SimulatedPrefix + "tt:1:1"
	require.NoError(t, projector.Process(t.Context(), waiting(ai)))
	assert.Empty(t, f.onStream(t, gateway.EgressStream(ai)))
	assert.Equal(t, []string{"1-0", "2-0"}, stream.acked)

	require.NoError(t, projector.Process(t.Context(), waiting("flight-1")))
	shown := f.onStream(t, gateway.EgressStream("flight-1"))
	require.Len(t, shown, 2, "its numbers and the bay, once each")
	assert.Contains(t, string(shown[0].Event.Payload), `"altitudeFtMsl":2000`)
}
