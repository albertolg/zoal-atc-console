package redis_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// A turn's number is where it goes in what the pilot said. A turn delivered
// again, to either console, keeps the one it has: a second number would leave
// a gap behind it that nothing ever fills.
func TestATurnSeenAgainKeepsItsNumber(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewTurnOrderStore(first), redisstore.NewTurnOrderStore(second)
	for _, step := range []struct {
		store        *redisstore.TurnOrderStore
		flight, turn string
		want         uint64
	}{
		{a, "ACA252", "turn-a", 1},
		{b, "ACA252", "turn-b", 2},
		{b, "ACA252", "turn-a", 1},
		{a, "ACA252", "turn-c", 3},
		{a, "WJA100", "turn-a", 1},
		// The counter's own field is called last, and a turn may be too.
		{a, "WJA100", "last", 2},
		{b, "WJA100", "last", 2},
	} {
		ordinal, err := step.store.Assign(t.Context(), step.flight, step.turn)
		require.NoError(t, err)
		assert.Equal(t, step.want, ordinal, "%s of %s", step.turn, step.flight)
	}
}

func TestATurnThatCannotBeNumberedIsRefused(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewTurnOrderStore(client)
	_, err := store.Assign(t.Context(), " ", "turn-a")
	require.Error(t, err)
	_, err = store.Assign(t.Context(), "ACA252", "")
	require.Error(t, err)

	require.NoError(t, client.Close())
	ordinal, err := store.Assign(t.Context(), "ACA252", "turn-a")
	require.ErrorContains(t, err, "turn-a")
	assert.Zero(t, ordinal)
}
