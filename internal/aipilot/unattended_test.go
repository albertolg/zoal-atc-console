package aipilot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// An aircraft parked with nobody aboard is reported, a third as often as others, and
// does nothing else: nobody reads its radio, and no pilot asks a position for a menu.
func TestAnUnattendedAircraftOnlyReportsWhereItIs(t *testing.T) {
	shared, own, streams := openConsole(t)
	pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a", TelemetryEvery: 100 * time.Millisecond},
		aipilot.PilotsConfig{Every: 20 * time.Millisecond}, nil)
	require.NoError(t, err)
	go func() { _ = pilots.Run(t.Context()) }()
	left := aircraft
	left.Unattended = true
	require.NoError(t, cockpit.Board(t.Context(), left, onStand(0)))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), left.FlightID, "test") })
	time.Sleep(750 * time.Millisecond)

	reports, err := streams.Tail(t.Context(), gateway.TelemetryStream, 32)
	require.NoError(t, err)
	assert.InDelta(t, 3, len(reports), 1, "at once and every 300 ms")
	assert.Equal(t, event.TypePluginTelemetry, reports[0].Event.Type)
	assert.Zero(t, decode[gateway.TelemetryReport](t, reports[0].Event).State.COM1FreqMHz)
	asked, err := streams.Tail(t.Context(), gateway.PanelStream, 1)
	require.NoError(t, err)
	assert.Empty(t, asked)
	exists, err := shared.Raw().Exists(t.Context(), shared.Key("stream", gateway.EgressStream(left.FlightID))).Result()
	require.NoError(t, err)
	assert.Zero(t, exists)
	_, minded := pilots.Snapshot(left.FlightID)
	assert.False(t, minded)
}
