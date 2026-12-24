package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func trailStore(t *testing.T) *redisstore.TrailStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewTrailStore(client, 5*time.Second)
}

// Telemetry arrives twice a second; the trail keeps a point every five, never
// goes backwards for a report delivered late, and skips a position that is no
// place at all.
func TestATrailIsThinnedFencedAndForgotten(t *testing.T) {
	store := trailStore(t)
	ctx := t.Context()
	start := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for i := range 30 {
		at := start.Add(time.Duration(i) * 500 * time.Millisecond)
		require.NoError(t, store.Extend(ctx, "flight-1", flight.TrailPoint{
			At: at, LatitudeDeg: 45.3 + float64(i)*0.001, LongitudeDeg: -75.6, AltitudeFtMSL: 3000, GroundspeedKts: 200,
		}))
	}
	// Late, and null island: neither is kept.
	require.NoError(t, store.Extend(ctx, "flight-1", flight.TrailPoint{At: start.Add(time.Second), LatitudeDeg: 1, LongitudeDeg: 1}))
	require.NoError(t, store.Extend(ctx, "flight-1", flight.TrailPoint{At: start.Add(time.Minute)}))

	trail, err := store.Trail(ctx, "flight-1")
	require.NoError(t, err)
	require.Len(t, trail, 3, "0s, 5s and 10s out of fifteen seconds of reports")
	assert.Equal(t, start, trail[0].At)
	assert.Equal(t, start.Add(10*time.Second), trail[2].At)
	assert.InDelta(t, 45.32, trail[2].LatitudeDeg, 1e-6)
	assert.Equal(t, 3000.0, trail[2].AltitudeFtMSL)

	require.NoError(t, store.Forget(ctx, "flight-1"))
	trail, err = store.Trail(ctx, "flight-1")
	require.NoError(t, err)
	assert.Empty(t, trail)
}
