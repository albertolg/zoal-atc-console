package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// A hold already over would be stored with no life left in it. It is refused
// before Redis, and leaves the runway free.
func TestAHoldThatIsAlreadyOverIsRefused(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewRunwayStore(client)
	over := holdFor("late", "07")
	over.Until = time.Now().Add(-time.Second)
	_, taken, err := store.Hold(t.Context(), over)
	require.Error(t, err)
	assert.False(t, taken)

	_, taken, err = store.Hold(t.Context(), holdFor("next", "07"))
	require.NoError(t, err)
	assert.True(t, taken)
}

// A release that names no flight frees nothing.
func TestAHoldIsReleasedOnlyByAFlight(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewRunwayStore(client)
	_, taken, err := store.Hold(t.Context(), holdFor("first", "07"))
	require.NoError(t, err)
	require.True(t, taken)

	require.Error(t, store.Release(t.Context(), "CYOW", "07", " "))
	standing, taken, err := store.Hold(t.Context(), holdFor("second", "07"))
	require.NoError(t, err)
	assert.False(t, taken)
	assert.Equal(t, "first", standing.FlightID)
}

// With no answer from Redis nobody has been given the runway.
func TestAHoldRedisDidNotAnswerIsNotTaken(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewRunwayStore(client)
	require.NoError(t, client.Close())
	_, taken, err := store.Hold(t.Context(), holdFor("first", "07"))
	require.Error(t, err)
	assert.False(t, taken)
	require.Error(t, store.Release(t.Context(), "CYOW", "07", "first"))
}
