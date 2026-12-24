package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func standStore(t *testing.T) *redisstore.StandStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStandStore(client)
}

func standFor(flight, stand string) contract.StandHold {
	return contract.StandHold{Facility: "CYUL", Stand: stand, FlightID: flight, Until: time.Now().Add(20 * time.Minute)}
}

// Two pilots landing a minute apart are never sent to the same gate.
func TestOnlyOneFlightHoldsAStand(t *testing.T) {
	store := standStore(t)

	standing, taken, err := store.Hold(t.Context(), standFor("first", "Gate 52"))
	require.NoError(t, err)
	assert.True(t, taken)
	assert.Equal(t, "first", standing.FlightID)

	standing, taken, err = store.Hold(t.Context(), standFor("second", "gate 52"))
	require.NoError(t, err)
	assert.False(t, taken, "the same gate however it is written")
	assert.Equal(t, "first", standing.FlightID, "and the refusal says who has it")

	_, taken, err = store.Hold(t.Context(), standFor("first", "Gate 52"))
	require.NoError(t, err)
	assert.True(t, taken, "the holder re-taking its own gate extends it")
}

// Only the holder gives a stand back; a stale release cannot free it for the
// flight that has it now.
func TestOnlyTheHolderReleasesAStand(t *testing.T) {
	store := standStore(t)
	_, _, err := store.Hold(t.Context(), standFor("first", "Gate 52"))
	require.NoError(t, err)

	require.NoError(t, store.Release(t.Context(), "CYUL", "Gate 52", "second"))
	_, taken, err := store.Hold(t.Context(), standFor("second", "Gate 52"))
	require.NoError(t, err)
	assert.False(t, taken)

	require.NoError(t, store.Release(t.Context(), "CYUL", "Gate 52", "first"))
	_, taken, err = store.Hold(t.Context(), standFor("second", "Gate 52"))
	require.NoError(t, err)
	assert.True(t, taken)
}
