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

func TestStreamsCanReclaimAnUnacknowledgedEntry(t *testing.T) {
	client, err := redisstore.Open(context.Background(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)

	require.NoError(t, streams.EnsureGroup(context.Background(), "controller-input-ground", "ground-workers"))
	envelope, err := event.New("turn-1", event.TypeControllerInput, time.Now(), map[string]string{"hello": "world"})
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), "controller-input-ground", envelope)
	require.NoError(t, err)

	deliveries, err := streams.ReadNew(context.Background(), "controller-input-ground", "ground-workers", "dead-worker", 1, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)

	recovered, err := streams.ClaimStale(context.Background(), "controller-input-ground", "ground-workers", "replacement", 0, 1)
	require.NoError(t, err)
	require.Len(t, recovered, 1)
	assert.Equal(t, "turn-1", recovered[0].Event.ID)
	require.NoError(t, streams.Ack(context.Background(), "controller-input-ground", "ground-workers", recovered[0].EntryID))
}

func TestPublishedEventsAppearInSharedDiagnosticFlow(t *testing.T) {
	client, err := redisstore.Open(context.Background(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)

	first, err := event.New("event-1", event.TypeTurnCompleted, time.Now(), map[string]string{"turn": "one"})
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), "stt-completed", first)
	require.NoError(t, err)
	recent, err := streams.RecentFlow(context.Background(), 10)
	require.NoError(t, err)
	require.Len(t, recent, 1)
	assert.Equal(t, "stt-completed", recent[0].Stream)
	assert.Equal(t, "event-1", recent[0].Event.ID)

	second, err := event.New("event-2", event.TypeTurnCompleted, time.Now(), map[string]string{"turn": "two"})
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), "stt-completed", second)
	require.NoError(t, err)
	following, err := streams.ReadFlow(context.Background(), recent[0].EntryID, 10, time.Second)
	require.NoError(t, err)
	require.Len(t, following, 1)
	assert.Equal(t, "event-2", following[0].Event.ID)
}
