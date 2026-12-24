package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// No address is a Redis inside the process, and it is still Redis: what the
// stores write there behaves the way it does against a real one.
func TestNoAddressRunsRedisInThisProcess(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: "memory"})
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	assert.True(t, client.InMemory())

	raw := client.Raw()
	require.NoError(t, raw.Set(t.Context(), client.Key("plain"), "kept", 0).Err())
	value, err := raw.Get(t.Context(), client.Key("plain")).Result()
	require.NoError(t, err)
	assert.Equal(t, "kept", value)
}

// Leases, idle records and timers all rely on a key going away on its own.
// The in-process server only expires a key when it is told time has passed,
// so a lease that never lapsed would hold a flight for ever.
func TestTheInProcessRedisExpiresKeysOnTheWallClock(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: "memory"})
	require.NoError(t, err)
	defer func() { _ = client.Close() }()

	key := client.Key("lease")
	require.NoError(t, client.Raw().Set(t.Context(), key, "holder", 300*time.Millisecond).Err())
	assert.Eventually(t, func() bool {
		exists, err := client.Raw().Exists(t.Context(), key).Result()
		return err == nil && exists == 0
	}, 3*time.Second, 50*time.Millisecond, "the lease never lapsed")
}

// An address is a real Redis, which this suite runs against.
func TestAnAddressIsNotInMemory(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	assert.False(t, client.InMemory())
}
