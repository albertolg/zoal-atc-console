package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func statStreams(t *testing.T) *redisstore.Streams {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStreams(client)
}

func published(t *testing.T, streams *redisstore.Streams, stream string, count int) {
	t.Helper()
	for range count {
		envelope, err := event.New("event-"+stream+"-"+time.Now().Format("150405.000000000"),
			event.TypeTurnCompleted, time.Now(), map[string]string{"n": stream})
		require.NoError(t, err)
		_, err = streams.Publish(t.Context(), stream, envelope)
		require.NoError(t, err)
	}
}

// The operational question a console cannot answer about itself: is work piling
// up, and is anybody taking it.
func TestStatsReportDepthAndWhatAGroupHasNotFinished(t *testing.T) {
	streams := statStreams(t)
	published(t, streams, "stt-completed", 3)
	require.NoError(t, streams.EnsureGroup(t.Context(), "stt-completed", "routing-workers"))

	// One message claimed and not acknowledged is one a console is working on.
	claimed, err := streams.ReadNew(t.Context(), "stt-completed", "routing-workers", "console-a", 1, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	stats, err := streams.Stats(t.Context(), "stt-completed")
	require.NoError(t, err)
	require.Len(t, stats, 1)
	assert.Equal(t, "stt-completed", stats[0].Stream)
	assert.Equal(t, int64(3), stats[0].Entries)
	require.Len(t, stats[0].Groups, 1)
	assert.Equal(t, "routing-workers", stats[0].Groups[0].Group)
	assert.Equal(t, int64(1), stats[0].Groups[0].Pending, "claimed and not acknowledged")
	assert.Equal(t, int64(2), stats[0].Groups[0].Lag, "never read at all")
	assert.Equal(t, int64(1), stats[0].Groups[0].Consumers)

	require.NoError(t, streams.Ack(t.Context(), "stt-completed", "routing-workers", claimed[0].EntryID))
	stats, err = streams.Stats(t.Context(), "stt-completed")
	require.NoError(t, err)
	assert.Zero(t, stats[0].Groups[0].Pending, "finished work is not pending work")
}

// A console hosts a subset of components, so most streams it knows about have
// never been written to. That is unremarkable rather than an error.
func TestAStreamNothingHasWrittenToIsNotReported(t *testing.T) {
	streams := statStreams(t)
	published(t, streams, "plugin-presence", 1)

	stats, err := streams.Stats(t.Context(),
		"plugin-presence", "controller-input-oceanic", "stt-dead-letter")
	require.NoError(t, err)
	require.Len(t, stats, 1)
	assert.Equal(t, "plugin-presence", stats[0].Stream)
}

// A stream with entries and no group at all is a queue nobody is reading, which
// is exactly the shape of a console that looks healthy and does nothing.
func TestAStreamWithNoReaderIsStillReported(t *testing.T) {
	streams := statStreams(t)
	published(t, streams, "stt-completed", 2)

	stats, err := streams.Stats(t.Context(), "stt-completed")
	require.NoError(t, err)
	require.Len(t, stats, 1)
	assert.Equal(t, int64(2), stats[0].Entries)
	assert.Empty(t, stats[0].Groups)
}
