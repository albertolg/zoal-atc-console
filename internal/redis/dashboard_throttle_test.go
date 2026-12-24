package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

var _ middleware.ThrottleStore = (*redisstore.DashboardThrottleStore)(nil)

// Two consoles behind the load balancer count one client once, and a client
// one of them marked is marked for the other (#1183).
func TestTheDashboardThrottleIsSharedByEveryConsole(t *testing.T) {
	prefix := redistest.Prefix(t)
	open := func() *redisstore.DashboardThrottleStore {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		return redisstore.NewDashboardThrottleStore(client)
	}
	a, b := open(), open()
	ctx := t.Context()

	n, err := a.Count(ctx, "ip:192.0.2.7:reads", time.Minute)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	n, err = b.Count(ctx, "ip:192.0.2.7:reads", time.Minute)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n, "the other console's read counted too")

	_, err = a.Distinct(ctx, "ip:192.0.2.7:routes", "f1", 10*time.Minute)
	require.NoError(t, err)
	_, err = b.Distinct(ctx, "ip:192.0.2.7:routes", "f1", 10*time.Minute)
	require.NoError(t, err)
	n, err = b.Distinct(ctx, "ip:192.0.2.7:routes", "f2", 10*time.Minute)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n, "one flight read twice is one flight")

	marked, err := b.Marked(ctx, "ip:192.0.2.7")
	require.NoError(t, err)
	assert.False(t, marked)
	require.NoError(t, a.Mark(ctx, "ip:192.0.2.7", time.Hour))
	marked, err = b.Marked(ctx, "ip:192.0.2.7")
	require.NoError(t, err)
	assert.True(t, marked)
}
