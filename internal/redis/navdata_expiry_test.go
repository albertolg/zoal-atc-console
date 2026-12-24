package redis_test

import (
	"strconv"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The dataset in use never expires; the one it replaced does, after the
// rollback window. On 17 November the live dataset had 27.8 of its 30 days
// left and nothing would have refreshed them.
func TestTheActiveDatasetIsKeptAndTheReplacedOneExpires(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewNavdataStore(client, 0, time.Hour)
	body, ref := sampleChunk(t)
	chunk := func(dataset string) string {
		return client.Key("navdata", "chunk", "{"+dataset+"}", string(ref.Kind), ref.Key)
	}
	manifest := func(dataset string) string { return client.Key("navdata", "manifest", dataset) }
	ttl := func(key string) time.Duration {
		left, err := client.Raw().TTL(t.Context(), key).Result()
		require.NoError(t, err)
		return left
	}
	for _, dataset := range []string{"dataset-a", "dataset-b"} {
		require.NoError(t, store.PutChunk(t.Context(), dataset, ref, body))
		require.NoError(t, store.PutManifest(t.Context(), navdata.Manifest{DatasetID: dataset}))
		assert.Greater(t, ttl(chunk(dataset)), time.Duration(0), "built and not yet active, it expires")
	}

	_, err = store.Activate(t.Context(), "dataset-a")
	require.NoError(t, err)
	assert.Equal(t, time.Duration(-1), ttl(chunk("dataset-a")), "the active dataset never expires")
	assert.Equal(t, time.Duration(-1), ttl(manifest("dataset-a")))

	_, err = store.Activate(t.Context(), "dataset-b")
	require.NoError(t, err)
	assert.Equal(t, time.Duration(-1), ttl(chunk("dataset-b")))
	assert.InDelta(t, time.Hour.Seconds(), ttl(chunk("dataset-a")).Seconds(), 5, "replaced, it has the rollback window")
	assert.InDelta(t, time.Hour.Seconds(), ttl(manifest("dataset-a")).Seconds(), 5)

	// A console starting up activates the dataset already active, which is
	// what keeps one built before this change.
	require.NoError(t, client.Raw().Expire(t.Context(), chunk("dataset-b"), time.Hour).Err())
	previous, err := store.Activate(t.Context(), "dataset-b")
	require.NoError(t, err)
	assert.Equal(t, "dataset-b", previous)
	assert.Equal(t, time.Duration(-1), ttl(chunk("dataset-b")))
	assert.InDelta(t, time.Hour.Seconds(), ttl(chunk("dataset-a")).Seconds(), 5, "and the one before it is left to expire")
}

// A whole world's dataset is thousands of chunks, read back a page at a time.
// Every one of them is kept, not only the first page.
func TestEveryChunkOfALargeDatasetIsKept(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewNavdataStore(client, 0, time.Hour)
	const chunks = 2500
	key := func(i int) string {
		return client.Key("navdata", "chunk", "{dataset-a}", string(navdata.KindAirports), strconv.Itoa(i))
	}
	pipe := client.Raw().Pipeline()
	for i := range chunks {
		pipe.Set(t.Context(), key(i), "chunk", time.Hour)
	}
	_, err := pipe.Exec(t.Context())
	require.NoError(t, err)

	_, err = store.Activate(t.Context(), "dataset-a")
	require.NoError(t, err)
	left := make([]*redisgo.DurationCmd, chunks)
	for i := range chunks {
		left[i] = pipe.TTL(t.Context(), key(i))
	}
	_, err = pipe.Exec(t.Context())
	require.NoError(t, err)
	expiring := 0
	for _, ttl := range left {
		if ttl.Val() != -1 {
			expiring++
		}
	}
	assert.Zero(t, expiring, "chunks of the dataset in use that will lapse under it")
}
