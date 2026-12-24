package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func aircraftStore(t *testing.T) *redisstore.AIAircraftStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store, err := redisstore.NewAIAircraftStore(client, time.Minute)
	require.NoError(t, err)
	return store
}

// The fleet's aircraft are fenced on the fleet lease: once a newer holder has
// saved one, an older holder that has not noticed it lost the fleet cannot put
// it back where it was.
func TestAKeptAircraftIsFencedOnTheFleetEpoch(t *testing.T) {
	store := aircraftStore(t)
	ctx := t.Context()
	at := time.UnixMilli(time.Now().UnixMilli())

	written, err := store.Save(ctx, "ai:tt:1:20261127", 3, []byte(`{"v":1}`), at)
	require.NoError(t, err)
	assert.True(t, written)
	written, err = store.Save(ctx, "ai:tt:1:20261127", 4, []byte(`{"v":2}`), at)
	require.NoError(t, err)
	assert.True(t, written, "the next holder flies it on")
	written, err = store.Save(ctx, "ai:tt:1:20261127", 3, []byte(`{"v":"stale"}`), at)
	require.NoError(t, err)
	assert.False(t, written, "the old holder is too late")

	kept, err := store.Load(ctx)
	require.NoError(t, err)
	require.Len(t, kept, 1)
	assert.Equal(t, uint64(4), kept[0].Epoch)
	assert.JSONEq(t, `{"v":2}`, string(kept[0].Body))
	assert.True(t, at.Equal(kept[0].SavedAt))

	require.NoError(t, store.Drop(ctx, "ai:tt:1:20261127", 3))
	held, err := store.Kept(ctx, "ai:tt:1:20261127")
	require.NoError(t, err)
	assert.True(t, held, "nor can it drop the newer holder's aircraft")
	require.NoError(t, store.Drop(ctx, "ai:tt:1:20261127", 4))
	kept, err = store.Load(ctx)
	require.NoError(t, err)
	assert.Empty(t, kept)
}
