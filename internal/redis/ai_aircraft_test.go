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
	store, _ := aircraftStoreAt(t, redistest.Addr())
	return store
}

// aircraftStoreAt is the store in the Redis at an address, and in the one a standalone
// console runs inside itself where that is empty.
func aircraftStoreAt(t *testing.T, addr string) (*redisstore.AIAircraftStore, *redisstore.Client) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: addr, Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store, err := redisstore.NewAIAircraftStore(client, time.Minute)
	require.NoError(t, err)
	return store, client
}

// The fleet's aircraft are fenced on the fleet lease: once a newer holder has
// saved one, an older holder that has not noticed it lost the fleet cannot put
// it back where it was.
func TestAKeptAircraftIsFencedOnTheFleetEpoch(t *testing.T) {
	store := aircraftStore(t)
	ctx := t.Context()
	at := time.UnixMilli(time.Now().UnixMilli())

	written, err := store.Save(ctx, "ai:tt:1:20261127", 3, []byte(`{"v":1}`), nil, at)
	require.NoError(t, err)
	assert.True(t, written)
	written, err = store.Save(ctx, "ai:tt:1:20261127", 4, []byte(`{"v":2}`), nil, at)
	require.NoError(t, err)
	assert.True(t, written, "the next holder flies it on")
	written, err = store.Save(ctx, "ai:tt:1:20261127", 3, []byte(`{"v":"stale"}`), nil, at)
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

// An aircraft nobody saved again before it lapsed is not flown on, and does not
// stay on the list of those that are.
func TestAnAircraftWhoseRecordLapsedLeavesTheFleet(t *testing.T) {
	client := isolatedClient(t)
	store, err := redisstore.NewAIAircraftStore(client, time.Minute)
	require.NoError(t, err)
	for _, id := range []string{"ai-1", "ai-2"} {
		_, err := store.Save(t.Context(), id, 1, []byte(id), nil, time.Now())
		require.NoError(t, err)
	}
	require.NoError(t, client.Raw().Del(t.Context(), client.Key("ai-aircraft", "{fleet}", "ai-1")).Err())

	kept, err := store.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, kept, 1)
	assert.Equal(t, "ai-2", kept[0].FlightID)
	listed, err := client.Raw().SMembers(t.Context(), client.Key("ai-aircraft", "{fleet}")).Result()
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-2"}, listed)
}

// An operator's request lands on any console and is carried out by the one that
// flies what it is about: read in the order asked, and taken once.
func TestTheFleetsRequestsAreReadInOrderAndTakenOnce(t *testing.T) {
	for kind, addr := range map[string]string{"redis": redistest.Addr(), "standalone": ""} {
		t.Run(kind, func(t *testing.T) {
			store, client := aircraftStoreAt(t, addr)
			theRequestsInOrder(t, store, client)
		})
	}
}

func theRequestsInOrder(t *testing.T, store *redisstore.AIAircraftStore, client *redisstore.Client) {
	waiting, err := store.Requests(t.Context(), 8)
	require.NoError(t, err)
	assert.Empty(t, waiting)

	for _, request := range []string{"board", "remove", "board another"} {
		require.NoError(t, store.Request(t.Context(), []byte(request)))
	}
	left, err := client.Raw().PTTL(t.Context(), client.Key("ai-aircraft", "{fleet}", "requests")).Result()
	require.NoError(t, err)
	assert.Positive(t, left, "a request nobody took must not surprise anybody an hour later")

	waiting, err = store.Requests(t.Context(), 2)
	require.NoError(t, err)
	assert.Equal(t, [][]byte{[]byte("board"), []byte("remove")}, waiting, "the oldest, and they stay in line")
	for _, first := range []bool{true, false} {
		taken, err := store.TakeRequest(t.Context(), []byte("remove"))
		require.NoError(t, err)
		assert.Equal(t, first, taken)
	}
	waiting, err = store.Requests(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, [][]byte{[]byte("board"), []byte("board another")}, waiting)
}

// Every console reads where every aircraft is, in one trip. One saved by an earlier
// build says nothing of it, and is listed all the same.
func TestWhereEveryAircraftIsIsListed(t *testing.T) {
	for kind, addr := range map[string]string{"redis": redistest.Addr(), "standalone": ""} {
		t.Run(kind, func(t *testing.T) {
			store, _ := aircraftStoreAt(t, addr)
			whereEachIs(t, store)
		})
	}
}

func whereEachIs(t *testing.T, store *redisstore.AIAircraftStore) {
	ctx, at := t.Context(), time.Now()
	for id, where := range map[string][]byte{"ai-1": []byte("here"), "ai-2": nil} {
		written, err := store.Save(ctx, id, 2, []byte("{}"), where, at)
		require.NoError(t, err)
		require.True(t, written)
	}
	listed, err := store.Listed(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"ai-1": []byte("here"), "ai-2": nil}, listed)

	_, err = store.Save(ctx, "ai-1", 1, []byte("{}"), []byte("stale"), at)
	require.NoError(t, err)
	require.NoError(t, store.Drop(ctx, "ai-2", 2))
	listed, err = store.Listed(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"ai-1": []byte("here")}, listed, "an older holder's save moves nothing")

	_, err = store.Save(ctx, "ai-1", 3, []byte("{}"), nil, at)
	require.NoError(t, err)
	listed, err = store.Listed(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"ai-1": nil}, listed, "nor is an old place kept beside a newer save")
}
