package gateway_test

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A cockpit is asked for its rate once, when it changes, and not with every report.
func TestACockpitIsAskedForItsRateWhenItChanges(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "paced"})
	asked := func() *wire.TelemetryControl {
		frame, spoke := a.hearRadio(10 * time.Second)
		require.True(t, spoke)
		control, ok := frame.(*wire.TelemetryControl)
		require.True(t, ok)
		return control
	}

	for range 3 {
		a.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{OnGround: true, GroundspeedKts: 14}})
	}
	assert.InDelta(t, 0.5, asked().IntervalSecs, 1e-9)
	for range 3 {
		a.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{GroundspeedKts: 150}})
	}
	assert.Zero(t, asked().IntervalSecs, "in the air it keeps its own")
	_, spoke := a.hearRadio(300 * time.Millisecond)
	assert.False(t, spoke, "and it is asked once")
}

// A console that sets no interval gets the default one: for four months it got none,
// and every reader of the stream read five reports a second of each pilot on the
// ground.
func TestReportsAreHeldToTheDefaultInterval(t *testing.T) {
	t.Parallel()
	began := time.Now().UTC()
	var later atomic.Int64
	f := newFacility(t, gateway.Config{Now: func() time.Time { return began.Add(time.Duration(later.Load())) }})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "held"})
	var published []float64
	require.NoError(t, f.streams.EnsureGroup(t.Context(), gateway.TelemetryStream, "counted"))
	for i, at := range []time.Duration{0, gateway.DefaultTelemetryInterval - time.Millisecond, gateway.DefaultTelemetryInterval} {
		later.Store(int64(at))
		for nth := range 3 {
			a.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{AltitudeFtMSL: float64(10*i + nth)}})
		}
		// Frames are read in order, so once this is answered for the reports are read.
		a.say(wire.SpeakAck{Type: wire.TypeSpeakAck, Generation: uint64(i + 1), OK: true})
		var read gateway.DeliveryResult
		require.True(t, await(t, f.streams, gateway.DeliveryStream, event.TypeDeliveryResult, &read))
	}
	deliveries, err := f.streams.ReadNew(t.Context(), gateway.TelemetryStream, "counted", "observer", 32, 200*time.Millisecond)
	require.NoError(t, err)
	for _, delivery := range deliveries {
		var report gateway.TelemetryReport
		require.NoError(t, json.Unmarshal(delivery.Event.Payload, &report))
		published = append(published, report.State.AltitudeFtMSL)
	}
	assert.Equal(t, []float64{0, 20}, published)
}
