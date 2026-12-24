package activation_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// What a console read and never acknowledged before it stopped is taken over
// by a console still running, as on every other stream. On 5 December 140
// position reports had sat with 24 consoles long gone for up to three days,
// and an ended session left the same way would leave every controller
// holding the flight the pilot started over.
func TestWhatAStoppedConsoleReadIsTakenOver(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)
	ctx := t.Context()

	left := map[string]string{
		gateway.TelemetryStream:   activation.TelemetryGroup,
		flight.SessionEndedStream: flight.SessionEndedGroup,
	}
	for stream, group := range left {
		require.NoError(t, streams.EnsureGroup(ctx, stream, group))
		envelope, err := event.New(stream+"-1", event.TypePluginTelemetry, time.Now().UTC(), map[string]string{})
		require.NoError(t, err)
		_, err = streams.Publish(ctx, stream, envelope)
		require.NoError(t, err)
		read, err := streams.ReadNew(ctx, stream, group, "gone-console", 10, time.Millisecond)
		require.NoError(t, err)
		require.Len(t, read, 1)
	}

	worker, err := activation.NewWorker(flights{}, &stations{}, pictures{}, newTimers(), newInterest(), streams,
		activation.WorkerConfig{
			Consumer: "console-b", WorldInterval: 2 * time.Second,
			ClaimIdle: 50 * time.Millisecond, ReadBlock: 20 * time.Millisecond,
		}, quiet())
	require.NoError(t, err)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { _ = worker.Run(run); close(done) }()
	t.Cleanup(func() { stop(); <-done })

	for stream, group := range left {
		assert.Eventually(t, func() bool {
			pending, err := client.Raw().XPending(ctx, client.Key("stream", stream), group).Result()
			return err == nil && pending.Count == 0
		}, 3*time.Second, 20*time.Millisecond, "%s was left with the console that stopped", stream)
	}
}
