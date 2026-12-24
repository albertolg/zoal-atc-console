package aipilot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// openConsole is one console's shared state, under a prefix of the test's own.
func openConsole(t *testing.T) (*redisstore.Client, *redisstore.OwnershipStore, *redisstore.Streams) {
	t.Helper()
	shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	own, err := redisstore.NewOwnershipStore(shared, "console-a", 0)
	require.NoError(t, err)
	return shared, own, redisstore.NewStreams(shared)
}

// bound sets the two ends of one of the pilot's delays for one test.
func bound(t *testing.T, shortest, longest *time.Duration, from, to time.Duration) {
	t.Helper()
	wasShortest, wasLongest := *shortest, *longest
	t.Cleanup(func() { *shortest, *longest = wasShortest, wasLongest })
	*shortest, *longest = from, to
}

// onStand is an aircraft standing at Ottawa with its radio on a channel.
func onStand(com1MHz float64) func(time.Time) wire.TelemetrySnapshot {
	return func(time.Time) wire.TelemetrySnapshot {
		return wire.TelemetrySnapshot{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true, COM1FreqMHz: com1MHz}
	}
}

// boardedOnGround is a pilot aboard on Ground's channel who calls as soon as a
// menu expects it, with the panel stream ready for pressed to read. The caller
// runs it.
func boardedOnGround(t *testing.T, own *redisstore.OwnershipStore, streams *redisstore.Streams, config aipilot.PilotsConfig) *aipilot.Pilots {
	t.Helper()
	bound(t, &aipilot.DwellMin, &aipilot.DwellMax, 0, time.Millisecond)
	config.Every = 20 * time.Millisecond
	pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a"}, config, nil)
	require.NoError(t, err)
	require.NoError(t, cockpit.Board(t.Context(), aircraft, onStand(121.9)))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
	require.NoError(t, streams.EnsureGroup(t.Context(), gateway.PanelStream, "test"))
	return pilots
}

// flyingOnDelivery is a pilot aboard on Delivery's channel and running, whose
// cockpit speaks without taking the time a voice does.
func flyingOnDelivery(t *testing.T, own *redisstore.OwnershipStore, streams *redisstore.Streams) (*aipilot.Pilots, *aipilot.Cockpit) {
	t.Helper()
	ctx := t.Context()
	pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a",
		Sleep: func(context.Context, time.Duration) error { return nil }},
		aipilot.PilotsConfig{Every: 20 * time.Millisecond}, nil)
	require.NoError(t, err)
	go func() { _ = pilots.Run(ctx) }()
	require.NoError(t, cockpit.Board(ctx, aircraft, onStand(119.4)))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
	return pilots, cockpit
}
