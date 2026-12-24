package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// A console that cannot reach its Redis does not start, and says which one.
func TestAnUnreachableRedisIsNamed(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: "127.0.0.1:1"})
	require.ErrorContains(t, err, "127.0.0.1:1")
	assert.Nil(t, client)
}

// Running consoles and recorded flights name these keys, so what a key is
// built from does not depend on stray separators or on a part left out.
func TestAKeyIsItsNonEmptyPartsUnderThePrefix(t *testing.T) {
	for prefix, want := range map[string]string{"": "atc:flight:ACA252", "  ": "atc:flight:ACA252", "lab:": "lab:flight:ACA252"} {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: prefix})
		require.NoError(t, err)
		assert.Equal(t, want, client.Key("flight", "", ":ACA252:"), "prefix %q", prefix)
		require.NoError(t, client.Close())
	}
}

// Two consoles on one Redis share what is under their prefix and nothing else.
func TestClientsOfOneRedisShareOnlyTheirPrefix(t *testing.T) {
	first, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: "one"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close() })
	require.NoError(t, first.Raw().Set(t.Context(), first.Key("fact"), "known", time.Minute).Err())

	for prefix, want := range map[string]int64{"one": 1, "two": 0} {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: first.Addr(), Prefix: prefix})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		assert.False(t, client.InMemory(), "it did not start the server it is using")
		found, err := client.Raw().Exists(t.Context(), client.Key("fact")).Result()
		require.NoError(t, err)
		assert.Equal(t, want, found, "prefix %q", prefix)
	}
}
