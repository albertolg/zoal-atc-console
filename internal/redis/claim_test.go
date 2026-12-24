package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// Two consoles asking for one name: the first has it, the second is told no,
// and once it is given back the next to ask has it.
func TestAClaimIsTheFirstConsoles(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	claims, err := redisstore.NewClaimStore(client, "traffic-flown", time.Minute)
	require.NoError(t, err)

	won, err := claims.Claim(t.Context(), "ai:tt:7:20261126", "console-a")
	require.NoError(t, err)
	assert.True(t, won)
	won, err = claims.Claim(t.Context(), "ai:tt:7:20261126", "console-b")
	require.NoError(t, err)
	assert.False(t, won, "console-a flies it")

	require.NoError(t, claims.Unclaim(t.Context(), "ai:tt:7:20261126"))
	won, err = claims.Claim(t.Context(), "ai:tt:7:20261126", "console-b")
	require.NoError(t, err)
	assert.True(t, won, "given back, it is the next console's")

	_, err = claims.Claim(t.Context(), " ", "console-a")
	assert.Error(t, err)
}
