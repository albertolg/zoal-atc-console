package fleet

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// With no pool a flight still squawks a discrete code of its own, the one
// the pool would have been asked for first.
func TestAFlightCaughtAloftWithNoPoolSquawksItsDerivedCode(t *testing.T) {
	got := quietSpawner(nil).squawk(t.Context(), "ai:tt:1:20261128")
	assert.Equal(t, codeValue(derivedSquawk("ai:tt:1:20261128")), got)
	assert.NotEqual(t, 1200, got)
}

// The code of a flight that has ended goes back to the pool for the next one,
// and nobody else's goes with it.
func TestAnEndedFlightsCodeGoesBackToThePool(t *testing.T) {
	codes := redisstore.NewBeaconStore(worldRedis(t))
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	code, assigned, err := codes.Assign(t.Context(), "ended", "4412")
	require.NoError(t, err)
	require.True(t, assigned)
	others, _, err := codes.Assign(t.Context(), "flying", "4413")
	require.NoError(t, err)

	releaseCode(t.Context(), codes, "ended", log)
	_, held, err := codes.HeldBy(t.Context(), code)
	require.NoError(t, err)
	assert.False(t, held)
	next, _, err := codes.Assign(t.Context(), "next", code)
	require.NoError(t, err)
	assert.Equal(t, code, next, "free for the next flight")

	// Delivery gives its own back too, so the second release finds nothing.
	releaseCode(t.Context(), codes, "ended", log)
	holder, _, err := codes.HeldBy(t.Context(), code)
	require.NoError(t, err)
	assert.Equal(t, "next", holder, "a second release does not take it from its new holder")
	holder, _, err = codes.HeldBy(t.Context(), others)
	require.NoError(t, err)
	assert.Equal(t, "flying", holder)
	assert.Empty(t, logged.String(), "neither is anything to warn of")
}

// A pool that cannot be reached is said and left to the lease.
func TestACodeThatCannotBeGivenBackIsReported(t *testing.T) {
	codes := redisstore.NewBeaconStore(worldRedis(t))
	var logged bytes.Buffer
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	releaseCode(stopped, codes, "ai:tt:1:20261128", slog.New(slog.NewTextHandler(&logged, nil)))
	assert.Contains(t, logged.String(), "flight_id=ai:tt:1:20261128")
	assert.Contains(t, logged.String(), "level=WARN")
}
