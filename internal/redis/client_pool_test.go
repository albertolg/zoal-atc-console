package redis_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A console flying a bank of aircraft holds one blocking stream read per
// aircraft on top of its workers. On 27 November sixty of them held every
// connection of the one shared pool, and a lease renewal waited behind them
// until the lease expired. A command must not wait on readers at all.
func TestBlockingReadersDoNotStarveCommands(t *testing.T) {
	ctx := context.Background()
	client, err := redisstore.Open(ctx, redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)

	pool := client.Raw().Options().PoolSize
	readers := pool + 20
	waiting := 3 * time.Second
	readCtx, cancel := context.WithCancel(ctx)
	var done sync.WaitGroup
	for i := range readers {
		stream := fmt.Sprintf("plugin-egress-reader-%d", i)
		require.NoError(t, streams.EnsureGroup(ctx, stream, "owners"))
		done.Go(func() {
			_, _ = streams.ReadNew(readCtx, stream, "owners", "reader", 1, waiting)
		})
	}
	t.Cleanup(func() { cancel(); done.Wait() })

	// At least a whole command pool's worth of readers is parked in
	// XREADGROUP before the command is timed: with one shared pool that is
	// every connection there is.
	require.Eventually(t, func() bool {
		list, err := client.Raw().ClientList(ctx).Result()
		if err != nil {
			return false
		}
		return countBlocked(list) >= pool
	}, 5*time.Second, 20*time.Millisecond,
		"the readers never parked: with one pool even CLIENT LIST found no connection")

	started := time.Now()
	require.NoError(t, client.Raw().Set(ctx, client.Key("pool-probe"), "1", time.Minute).Err())
	require.Less(t, time.Since(started), 500*time.Millisecond,
		"a command waited for a connection held by a blocking read")
}

func countBlocked(clientList string) int {
	return strings.Count(clientList, "cmd=xreadgroup")
}
