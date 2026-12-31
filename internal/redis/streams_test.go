package redis_test

import (
	"context"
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

// inputEnvelope is a controller input named id.
func inputEnvelope(t *testing.T, id string) event.Envelope {
	t.Helper()
	envelope, err := event.New(id, event.TypeControllerInput, time.Now(), map[string]string{"id": id})
	require.NoError(t, err)
	return envelope
}

// publishInputs publishes a controller input for each ID and returns their
// entry IDs.
func publishInputs(t *testing.T, streams *redisstore.Streams, stream string, ids ...string) []string {
	t.Helper()
	entries := make([]string, 0, len(ids))
	for _, id := range ids {
		entry, err := streams.Publish(t.Context(), stream, inputEnvelope(t, id))
		require.NoError(t, err)
		entries = append(entries, entry)
	}
	return entries
}

func deliveredIDs(deliveries []event.Delivery) []string {
	ids := make([]string, 0, len(deliveries))
	for _, delivery := range deliveries {
		ids = append(ids, delivery.Event.ID)
	}
	return ids
}

// A pilot's words said while no console was running are still there for the
// first one to start, and a second start does not go back over them.
func TestAGroupBeginsWithWhatWasSaidBeforeIt(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	publishInputs(t, streams, "work", "before")
	require.NoError(t, streams.EnsureGroup(t.Context(), "work", "workers"))
	read, err := streams.ReadNew(t.Context(), "work", "workers", "console-a", 10, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, []string{"before"}, deliveredIDs(read))

	require.NoError(t, streams.EnsureGroup(t.Context(), "work", "workers"))
	read, err = streams.ReadNew(t.Context(), "work", "workers", "console-a", 10, time.Millisecond)
	require.NoError(t, err)
	assert.Empty(t, read, "nothing new is not an error, and nothing is read twice")
}

// A flight's queue ages out once the flight is gone. A pilot who comes back
// before then is subscribed to a queue that must not vanish under them.
func TestAnExpiringStreamIsKeptOnceSomebodyReadsItAgain(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	publishInputs(t, streams, "plugin-egress-a", "reply")
	left := func() time.Duration {
		ttl, err := client.Raw().PTTL(t.Context(), client.Key("stream", "plugin-egress-a")).Result()
		require.NoError(t, err)
		return ttl
	}
	require.NoError(t, streams.ExpireStream(t.Context(), "plugin-egress-a", 0))
	assert.Negative(t, left(), "no time given is no expiry, not an expiry now")
	require.NoError(t, streams.ExpireStream(t.Context(), "plugin-egress-a", time.Hour))
	assert.Greater(t, left(), 50*time.Minute)

	require.NoError(t, streams.EnsureGroup(t.Context(), "plugin-egress-a", "owners"))
	assert.Negative(t, left())
	read, err := streams.ReadNew(t.Context(), "plugin-egress-a", "owners", "console-a", 1, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, []string{"reply"}, deliveredIDs(read))
}

func TestAnEnvelopeThatIsNotCompleteIsNotPublished(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	envelope := inputEnvelope(t, "turn-1")
	envelope.ID = ""
	_, err := streams.Publish(t.Context(), "work", envelope)
	require.Error(t, err)
	stats, err := streams.Stats(t.Context(), "work", "event-flow")
	require.NoError(t, err)
	assert.Empty(t, stats)
}

// Envelopes that go out together each land on their own stream and in the
// journal, and one that cannot be sent is said without stopping the others.
func TestEnvelopesPublishedTogetherEachReachTheirStream(t *testing.T) {
	for name, addr := range map[string]string{"redis": redistest.Addr(), "standalone": ""} {
		t.Run(name, func(t *testing.T) {
			client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: addr, Prefix: redistest.Prefix(t)})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })
			streams := redisstore.NewStreams(client)
			require.NoError(t, client.Raw().Set(t.Context(), client.Key("stream", "blocked"), "not a stream", 0).Err())

			err = streams.PublishEach(t.Context(), []event.Addressed{
				{Stream: "alpha", Event: inputEnvelope(t, "one")},
				{Stream: "alpha", Event: event.Envelope{ID: "incomplete"}},
				{Stream: "blocked", Event: inputEnvelope(t, "refused")},
				{Stream: "bravo", Event: inputEnvelope(t, "two")},
			})
			require.ErrorContains(t, err, "incomplete")

			for stream, want := range map[string]string{"alpha": "one", "bravo": "two"} {
				entries, err := streams.Tail(t.Context(), stream, 10)
				require.NoError(t, err)
				assert.Equal(t, []string{want}, deliveredIDs(entries))
			}
			flow, err := streams.RecentFlow(t.Context(), 10)
			require.NoError(t, err)
			require.Len(t, flow, 3)
			assert.Equal(t, "alpha", flow[0].Stream)

			require.Error(t, streams.PublishEach(t.Context(), []event.Addressed{
				{Stream: "blocked", Event: inputEnvelope(t, "refused")}}), "a stream that refused it")
			require.NoError(t, streams.PublishEach(t.Context(), nil))
		})
	}
}

// The journal is a diagnostic. An event is published whether or not the journal
// took its copy: an error would have the caller publish it again.
func TestAJournalThatRefusesACopyDoesNotFailThePublish(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	require.NoError(t, client.Raw().Set(t.Context(), client.Key("stream", "event-flow"), "not a stream", time.Minute).Err())
	entries := publishInputs(t, streams, "work", "turn-1")
	assert.NotEmpty(t, entries[0])
	tail, err := streams.Tail(t.Context(), "work", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"turn-1"}, deliveredIDs(tail))

	_, err = streams.RecentFlow(t.Context(), 0)
	require.Error(t, err)
	_, err = streams.TraceFlow(t.Context(), "turn-1", 0)
	require.Error(t, err)
}

// One identifier follows a turn through every stream it crossed, beginning
// with the event that started it.
func TestATraceIsEveryHopOfOneTurnOldestFirst(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	turn, other := inputEnvelope(t, "turn-1"), inputEnvelope(t, "turn-2")
	decided, spoken := inputEnvelope(t, "decided"), inputEnvelope(t, "spoken")
	decided.Trace(turn)
	spoken.Trace(decided)
	for _, hop := range []struct {
		stream   string
		envelope event.Envelope
	}{
		{"stt-completed", turn}, {"stt-completed", other},
		{"controller-outcome-tower", decided}, {"transmission-aired", spoken},
	} {
		_, err := streams.Publish(t.Context(), hop.stream, hop.envelope)
		require.NoError(t, err)
	}

	hops := func(correlation string, scan int64) []string {
		records, err := streams.TraceFlow(t.Context(), correlation, scan)
		require.NoError(t, err)
		var names []string
		for _, record := range records {
			names = append(names, record.Stream+" "+record.Event.ID)
		}
		return names
	}
	assert.Equal(t, []string{"stt-completed turn-1", "controller-outcome-tower decided", "transmission-aired spoken"},
		hops(" turn-1 ", 0))
	assert.Equal(t, []string{"transmission-aired spoken"}, hops("turn-1", 1), "only as far back as was asked")
	assert.Empty(t, hops("turn-9", 0))
	_, err := streams.TraceFlow(t.Context(), " ", 0)
	require.Error(t, err, "no identifier would match every event that has none")
}

// A dead letter is read by an operator, not taken: no group moves for it.
func TestATailIsTheNewestEntriesAndTakesNothing(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	publishInputs(t, streams, "stt-dead-letter", "one", "two", "three")
	require.NoError(t, streams.EnsureGroup(t.Context(), "stt-dead-letter", "workers"))

	tail, err := streams.Tail(t.Context(), "stt-dead-letter", 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"two", "three"}, deliveredIDs(tail), "newest last")
	read, err := streams.ReadNew(t.Context(), "stt-dead-letter", "workers", "console-a", 10, time.Millisecond)
	require.NoError(t, err)
	assert.Len(t, read, 3)

	none, err := streams.Tail(t.Context(), "never-written", 2)
	require.NoError(t, err)
	assert.Empty(t, none)
}

// An entry is taken from a console only once that console has been quiet with
// it: one still working renews its claim, and one giving up says so.
func TestAnEntryIsTakenOnlyFromAConsoleThatLetItGo(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	require.NoError(t, streams.EnsureGroup(ctx, "work", "workers"))
	entry := publishInputs(t, streams, "work", "turn-1")[0]
	_, err := streams.ReadNew(ctx, "work", "workers", "console-a", 1, time.Millisecond)
	require.NoError(t, err)
	take := func(consumer string) []string {
		taken, err := streams.Take(ctx, "work", "workers", consumer, time.Minute, entry)
		require.NoError(t, err)
		return deliveredIDs(taken)
	}
	assert.Empty(t, take("console-b"), "just read, and still being worked")

	// Long idle, and then renewed.
	require.NoError(t, streams.Release(ctx, "work", "workers", "console-a", time.Hour, entry))
	require.NoError(t, streams.Hold(ctx, "work", "workers", "console-a", entry))
	assert.Empty(t, take("console-b"), "its console had renewed its claim")
	held, err := client.Raw().XPendingExt(ctx, &redisgo.XPendingExtArgs{
		Stream: client.Key("stream", "work"), Group: "workers", Start: "-", End: "+", Count: 10,
	}).Result()
	require.NoError(t, err)
	require.Len(t, held, 1)
	assert.Equal(t, "console-a", held[0].Consumer)
	assert.Equal(t, int64(1), held[0].RetryCount, "holding is not a redelivery")

	require.NoError(t, streams.Release(ctx, "work", "workers", "console-a", time.Hour, entry))
	assert.Equal(t, []string{"turn-1"}, take("console-b"))
	assert.Empty(t, take("console-c"), "taken once")

	require.NoError(t, streams.Ack(ctx, "work", "workers", entry))
	assert.Empty(t, take("console-c"), "finished work is not taken")
}

// An entry trimmed off the stream has nothing left to decide, and stops being
// owed to anybody.
func TestATrimmedEntryIsTakenByNobody(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	require.NoError(t, streams.EnsureGroup(ctx, "work", "workers"))
	entries := publishInputs(t, streams, "work", "trimmed", "kept")
	_, err := streams.ReadNew(ctx, "work", "workers", "console-a", 2, time.Millisecond)
	require.NoError(t, err)
	require.NoError(t, client.Raw().XDel(ctx, client.Key("stream", "work"), entries[0]).Err())

	taken, err := streams.Take(ctx, "work", "workers", "console-b", 0, entries...)
	require.NoError(t, err)
	assert.Equal(t, []string{"kept"}, deliveredIDs(taken))
	stats, err := streams.Stats(ctx, "work")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats[0].Groups[0].Pending)
}

// Redis looks at ten pending entries for each one asked for. An abandoned one
// behind a long run of live ones is still found.
func TestAnAbandonedEntryIsFoundBehindManyLiveOnes(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	require.NoError(t, streams.EnsureGroup(ctx, "work", "workers"))
	var ids []string
	for n := range 60 {
		ids = append(ids, fmt.Sprintf("turn-%d", n))
	}
	entries := publishInputs(t, streams, "work", ids...)
	_, err := streams.ReadNew(ctx, "work", "workers", "console-a", 60, time.Millisecond)
	require.NoError(t, err)
	require.NoError(t, streams.Release(ctx, "work", "workers", "console-a", time.Hour, entries[59]))

	claimed, err := streams.ClaimStale(ctx, "work", "workers", "console-b", time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"turn-59"}, deliveredIDs(claimed))

	claimed, err = streams.ClaimStale(ctx, "work", "workers", "console-b", 0, 0)
	require.NoError(t, err)
	assert.Len(t, claimed, 32, "one console does not take the whole backlog")
}

// Naming no entry is not naming every entry.
func TestNoEntriesNamedIsNothingDone(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	ctx := t.Context()
	require.NoError(t, streams.EnsureGroup(ctx, "work", "workers"))
	publishInputs(t, streams, "work", "turn-1")
	_, err := streams.ReadNew(ctx, "work", "workers", "console-a", 1, time.Millisecond)
	require.NoError(t, err)

	require.NoError(t, streams.Ack(ctx, "work", "workers"))
	require.NoError(t, streams.Hold(ctx, "work", "workers", "console-b"))
	require.NoError(t, streams.Release(ctx, "work", "workers", "console-b", time.Hour))
	taken, err := streams.Take(ctx, "work", "workers", "console-b", 0)
	require.NoError(t, err)
	assert.Empty(t, taken)
	stats, err := streams.Stats(ctx, "work")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats[0].Groups[0].Pending)
	assert.Equal(t, int64(1), stats[0].Groups[0].Consumers)
}

// unreadable is an entry no envelope can be read from.
func unreadable() map[string]map[string]any {
	return map[string]map[string]any{
		"no envelope":    {"stream": "work", "other": "field"},
		"half envelope":  {"stream": "work", "envelope": `{"id":`},
		"wrong envelope": {"stream": "work", "envelope": `{"id":"evt-1","type":"weather.reported","schema_version":"one"}`},
	}
}

// One bad entry is its reader's to set aside, under its entry ID. Failing the
// read would keep the work beside it from ever being done, on every console.
func TestAnUnreadableEntryDoesNotHoldUpTheWorkBesideIt(t *testing.T) {
	for name, values := range unreadable() {
		t.Run(name, func(t *testing.T) {
			client, _ := redisClients(t)
			streams := redisstore.NewStreams(client)
			ctx := t.Context()
			require.NoError(t, client.Raw().XAdd(ctx, &redisgo.XAddArgs{
				Stream: client.Key("stream", "work"), ID: "5-1", Values: values,
			}).Err())
			good, err := event.New("evt-2", event.TypeWeatherReported, time.Now().UTC(), map[string]string{"a": "b"})
			require.NoError(t, err)
			_, err = streams.Publish(ctx, "work", good)
			require.NoError(t, err)
			require.NoError(t, streams.EnsureGroup(ctx, "work", "workers"))

			reads := map[string]func() ([]event.Delivery, error){
				"new": func() ([]event.Delivery, error) {
					return streams.ReadNew(ctx, "work", "workers", "console-a", 10, time.Millisecond)
				},
				"stale": func() ([]event.Delivery, error) {
					return streams.ClaimStale(ctx, "work", "workers", "console-b", 0, 10)
				},
				"taken": func() ([]event.Delivery, error) { return streams.Take(ctx, "work", "workers", "console-c", 0, "5-1") },
				"tail":  func() ([]event.Delivery, error) { return streams.Tail(ctx, "work", 10) },
			}
			for _, read := range []string{"new", "stale", "taken", "tail"} {
				deliveries, err := reads[read]()
				require.NoError(t, err, read)
				require.NotEmpty(t, deliveries, read)
				assert.Equal(t, event.Delivery{EntryID: "5-1"}, deliveries[0], read)
				if read != "taken" {
					require.Len(t, deliveries, 2, read)
					assert.Equal(t, "evt-2", deliveries[1].Event.ID, read)
				}
			}
		})
	}
}

// The journal is read by people, who are told which entry to go and look at.
func TestAnUnreadableJournalEntryIsNamed(t *testing.T) {
	entries := unreadable()
	entries["no stream"] = map[string]any{"envelope": `{"id":"evt-1"}`}
	for name, values := range entries {
		t.Run(name, func(t *testing.T) {
			client, _ := redisClients(t)
			streams := redisstore.NewStreams(client)
			ctx := t.Context()
			require.NoError(t, client.Raw().XAdd(ctx, &redisgo.XAddArgs{
				Stream: client.Key("stream", "event-flow"), ID: "5-1", Values: values,
			}).Err())
			_, err := streams.RecentFlow(ctx, 1)
			require.ErrorContains(t, err, "5-1")
			_, err = streams.ReadFlow(ctx, "0-0", 1, time.Millisecond)
			require.ErrorContains(t, err, "5-1")
		})
	}
}

// With no place given, following the flow begins with what comes next.
func TestFollowingTheFlowFromNowSkipsWhatHasPassed(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	publishInputs(t, streams, "work", "passed")
	records, err := streams.ReadFlow(t.Context(), "", 0, time.Millisecond)
	require.NoError(t, err)
	assert.Empty(t, records)
}

// A worker that cannot reach Redis has to know it, or it takes an outage for a
// quiet facility and unacknowledged work for finished.
func TestAStreamWithNoRedisIsAnErrorAndNotAQuietOne(t *testing.T) {
	client, _ := redisClients(t)
	streams := redisstore.NewStreams(client)
	require.NoError(t, client.Close())
	ctx := t.Context()
	for name, ask := range map[string]func() error{
		"ensure group": func() error { return streams.EnsureGroup(ctx, "work", "workers") },
		"publish":      func() error { _, err := streams.Publish(ctx, "work", inputEnvelope(t, "turn-1")); return err },
		"read":         func() error { _, err := streams.ReadNew(ctx, "work", "workers", "a", 1, time.Millisecond); return err },
		"claim":        func() error { _, err := streams.ClaimStale(ctx, "work", "workers", "a", 0, 1); return err },
		"hold":         func() error { return streams.Hold(ctx, "work", "workers", "a", "5-1") },
		"take":         func() error { _, err := streams.Take(ctx, "work", "workers", "a", 0, "5-1"); return err },
		"release":      func() error { return streams.Release(ctx, "work", "workers", "a", 0, "5-1") },
		"expire":       func() error { return streams.ExpireStream(ctx, "work", time.Hour) },
		"ack":          func() error { return streams.Ack(ctx, "work", "workers", "5-1") },
		"stats":        func() error { _, err := streams.Stats(ctx, "work"); return err },
		"tail":         func() error { _, err := streams.Tail(ctx, "work", 1); return err },
	} {
		assert.ErrorContains(t, ask(), "work", name)
	}
	_, err := streams.ReadFlow(ctx, "", 1, time.Millisecond)
	require.Error(t, err)
}
