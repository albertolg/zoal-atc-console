package redis_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// An earlier input of a flight held by another console is found however much
// is pending ahead of it. The list was read 256 entries at a time from the
// oldest, and once: on 4 December a crash-looping console left 1,623 Center
// inputs pending, and an earlier input of a flight past the first 256 was not
// seen, so a later one was decided before it.
func TestPendingBeforeSeesPastAFullPage(t *testing.T) {
	// The in-process Redis of a console given no address is asked the same way.
	for name, addr := range map[string]string{"shared": redistest.Addr(), "in process": ""} {
		t.Run(name, func(t *testing.T) { pendingBeforeSeesPastAFullPage(t, addr) })
	}
}

func pendingBeforeSeesPastAFullPage(t *testing.T, addr string) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: addr, Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	require.NoError(t, streams.EnsureGroup(ctx, "inputs", "role"))

	publish := func(id, flight string) {
		envelope, err := event.New(id, event.TypeControllerInput, time.Now().UTC(), map[string]string{"id": id})
		require.NoError(t, err)
		envelope.FlightID = flight
		_, err = streams.Publish(ctx, "inputs", envelope)
		require.NoError(t, err)
	}
	for i := range 300 {
		publish(fmt.Sprintf("other-%d", i), fmt.Sprintf("other-%d", i))
	}
	publish("earlier", "ours")
	publish("later", "ours")

	held, err := streams.ReadNew(ctx, "inputs", "role", "console-a", 301, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, held, 301)
	mine, err := streams.ReadNew(ctx, "inputs", "role", "console-b", 1, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, mine, 1)

	none, err := streams.PendingBefore(ctx, "inputs", "role", held[0].EntryID, 0)
	require.NoError(t, err)
	assert.Empty(t, none, "nothing is pending before the first entry")

	pending, err := streams.PendingBefore(ctx, "inputs", "role", mine[0].EntryID, 0)
	require.NoError(t, err)
	assert.Len(t, pending, 301, "every earlier entry once, and not the one asked about")
	found := false
	for _, entry := range pending {
		if entry.FlightID == "ours" {
			found = true
			assert.Equal(t, "console-a", entry.Consumer)
		}
	}
	assert.True(t, found, "the earlier input of the flight, behind 300 others, was not seen")
}
