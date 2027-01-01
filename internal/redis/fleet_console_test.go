package redis_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Each console reads what every one says with its own just written, and a console that
// has gone is taken off.
func TestConsolesReadWhatEachSaysOfItself(t *testing.T) {
	store := redisstore.NewFleetConsoleStore(isolatedClient(t))
	all, err := store.Exchange(t.Context(), "console-a", []byte("a1"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"console-a": []byte("a1")}, all)
	all, err = store.Exchange(t.Context(), "console-b", []byte("b1"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"console-a": []byte("a1"), "console-b": []byte("b1")}, all)

	require.NoError(t, store.Remove(t.Context()), "nobody has gone")
	require.NoError(t, store.Remove(t.Context(), "console-a"))
	all, err = store.Exchange(t.Context(), "console-b", []byte("b2"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"console-b": []byte("b2")}, all)
}
