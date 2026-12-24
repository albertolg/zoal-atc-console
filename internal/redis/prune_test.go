package redis_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A console scaled down or restarted never reads again under its name. Its
// name is forgotten once it holds nothing; a console still holding work, or
// still reading, keeps its own.
func TestADeadConsumerIsForgottenAndALiveOneKept(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	require.NoError(t, streams.EnsureGroup(ctx, "work", "workers"))
	for _, id := range []string{"a", "b"} {
		envelope, err := event.New(id, event.TypeControllerInput, time.Now().UTC(), map[string]string{"id": id})
		require.NoError(t, err)
		_, err = streams.Publish(ctx, "work", envelope)
		require.NoError(t, err)
	}

	// console-dead read one entry and acknowledged it; console-holding read
	// one and holds it.
	read, err := streams.ReadNew(ctx, "work", "workers", "console-dead", 1, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, read, 1)
	require.NoError(t, streams.Ack(ctx, "work", "workers", read[0].EntryID))
	_, err = streams.ReadNew(ctx, "work", "workers", "console-holding", 1, time.Millisecond)
	require.NoError(t, err)

	// Idle well past the threshold, and console-live well inside it: with a
	// 100 ms threshold, a full test run on a loaded machine left console-live
	// idle for longer than that between its read and the prune, and pruned it.
	const idle = time.Second
	time.Sleep(idle + 200*time.Millisecond)
	// console-live has just looked.
	_, err = streams.ReadNew(ctx, "work", "workers", "console-live", 1, time.Millisecond)
	require.NoError(t, err)

	pruned, err := streams.PruneConsumers(ctx, idle)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	consumers, err := client.Raw().XInfoConsumers(context.Background(), client.Key("stream", "work"), "workers").Result()
	require.NoError(t, err)
	var names []string
	for _, consumer := range consumers {
		names = append(names, consumer.Name)
	}
	assert.ElementsMatch(t, []string{"console-holding", "console-live"}, names,
		"pruning took a consumer holding work, or one still reading")
}

// A console joins some fifty groups, and leaves its name in every one.
func TestADeadConsumerIsForgottenInEveryGroup(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	for stream, groups := range map[string][]string{"plugin-presence": {"flights", "recording"}, "stt-completed": {"routing"}} {
		for _, group := range groups {
			require.NoError(t, streams.EnsureGroup(ctx, stream, group))
			_, err := streams.ReadNew(ctx, stream, group, "console-dead", 1, time.Millisecond)
			require.NoError(t, err)
		}
	}
	// A stream nobody reads has nobody to forget.
	published(t, streams, "stt-dead-letter", 1)

	pruned, err := streams.PruneConsumers(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, 3, pruned)
	stats, err := streams.Stats(ctx, "stt-dead-letter")
	require.NoError(t, err)
	assert.Equal(t, []redisstore.StreamStat{{Stream: "stt-dead-letter", Entries: 1}}, stats)
	pruned, err = streams.PruneConsumers(ctx, 0)
	require.NoError(t, err)
	assert.Zero(t, pruned)

	require.NoError(t, client.Close())
	_, err = streams.PruneConsumers(ctx, 0)
	require.Error(t, err)
}
