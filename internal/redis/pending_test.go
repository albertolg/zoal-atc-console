package redis_test

import (
	"fmt"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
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

// What is pending is asked for a page at a time and between two exact entries,
// and the edges of both fall where an ID's sequence number runs out.
func TestPendingBeforeIsExactWhereEntryNumbersRunOut(t *testing.T) {
	onBothServers(t, func(t *testing.T, client *redisstore.Client) {
		streams := redisstore.NewStreams(client)
		ctx := t.Context()
		require.NoError(t, streams.EnsureGroup(ctx, "inputs", "role"))
		// A full page, the last of it the highest number one millisecond has.
		var ids []string
		for sequence := range 255 {
			ids = append(ids, fmt.Sprintf("5-%d", sequence+1))
		}
		ids = append(ids, "5-18446744073709551615", "6-0", "6-1")
		for _, id := range ids {
			require.NoError(t, client.Raw().XAdd(ctx, &redisgo.XAddArgs{
				Stream: client.Key("stream", "inputs"), ID: id,
				Values: map[string]any{"envelope": `{"flight_id":"ours"}`},
			}).Err())
		}
		_, err := streams.ReadNew(ctx, "inputs", "role", "console-a", int64(len(ids)), time.Millisecond)
		require.NoError(t, err)

		for _, ask := range []struct {
			before string
			count  int64
			want   []string
		}{
			{"6-1", 0, ids[:257]},
			{"6-0", 0, ids[:256]},
			{"6-1", 3, ids[:3]},
			{"5-1", 0, nil},
		} {
			pending, err := streams.PendingBefore(ctx, "inputs", "role", ask.before, ask.count)
			require.NoError(t, err)
			var got []string
			for _, entry := range pending {
				got = append(got, entry.EntryID)
			}
			assert.Equal(t, ask.want, got, "%d before %s", ask.count, ask.before)
		}
	})
}

// An entry trimmed from the stream, or one that cannot be read, is about no
// flight: it holds up nobody's later input.
func TestAPendingEntryThatCannotBeReadIsAboutNoFlight(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	key := client.Key("stream", "inputs")
	require.NoError(t, streams.EnsureGroup(ctx, "inputs", "role"))
	for index, values := range []map[string]any{
		{"envelope": `{"flight_id":"trimmed"}`},
		{"envelope": "{half"},
		{"other": "field"},
		{"envelope": `{"flight_id":"ours"}`},
	} {
		require.NoError(t, client.Raw().XAdd(ctx, &redisgo.XAddArgs{
			Stream: key, ID: fmt.Sprintf("1-%d", index+1), Values: values,
		}).Err())
	}
	require.NoError(t, client.Raw().XReadGroup(ctx, &redisgo.XReadGroupArgs{
		Group: "role", Consumer: "console-a", Streams: []string{key, ">"},
	}).Err())
	require.NoError(t, client.Raw().XDel(ctx, key, "1-1").Err())

	pending, err := streams.PendingBefore(ctx, "inputs", "role", "2-0", 0)
	require.NoError(t, err)
	flights := map[string]string{}
	for _, entry := range pending {
		flights[entry.EntryID] = entry.FlightID
	}
	assert.Equal(t, map[string]string{"1-1": "", "1-2": "", "1-3": "", "1-4": "ours"}, flights)
}

// An input whose predecessors are unknown is not one with none.
func TestPendingBeforeSaysWhenItCannotTell(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	for _, id := range []string{"", "soon", "5-soon"} {
		_, err := streams.PendingBefore(t.Context(), "inputs", "role", id, 0)
		require.Error(t, err, "%q", id)
	}
	_, err := streams.PendingBefore(t.Context(), "inputs", "role", "5-1", 0)
	require.Error(t, err, "a group that is not there")
}
