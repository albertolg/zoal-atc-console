package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// Two consoles weighing one observation from one decision: the first is
// recorded, the second refused, and both then read the first.
func TestARunwayIsDecidedOnceAtEachRevision(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewRunwayDecisionStore(client)

	_, revision, held, err := store.Decided(t.Context(), "cyow")
	require.NoError(t, err)
	assert.False(t, held)
	assert.Zero(t, revision)

	at := time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)
	first := runwayinuse.Decision{Ident: "25", Reason: "most into wind", BasedOn: at, Since: at}
	won, err := store.Decide(t.Context(), "CYOW", 0, first)
	require.NoError(t, err)
	assert.True(t, won)

	second := first
	second.Ident = "07"
	won, err = store.Decide(t.Context(), "CYOW", 0, second)
	require.NoError(t, err)
	assert.False(t, won, "a decision from a revision already overtaken was recorded")

	decided, revision, held, err := store.Decided(t.Context(), "CYOW")
	require.NoError(t, err)
	require.True(t, held)
	assert.Equal(t, int64(1), revision)
	assert.Equal(t, "25", decided.Ident)
	assert.True(t, decided.BasedOn.Equal(at))

	won, err = store.Decide(t.Context(), "CYOW", 1, second)
	require.NoError(t, err)
	assert.True(t, won)
}
