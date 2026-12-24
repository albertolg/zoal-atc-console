package redis_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A long-haul flight is still talking to the facility well past twelve hours,
// and its chat window must not empty in the air.
func TestAConversationOutlivesALongHaulFlight(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewConversationStore(client, 0)

	require.NoError(t, store.Append(t.Context(), "flight-1", "line-1", conversation.Entry{
		Kind: "atc", Text: "AC21, radar contact.", At: time.Now(),
	}))

	left, err := client.Raw().PTTL(t.Context(), client.Key("conversation", "flight-1")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 20*time.Hour)
}

func said(kind, text, turn string, at time.Time) conversation.Entry {
	return conversation.Entry{Kind: kind, Text: text, TurnID: turn, At: at}
}

func linesOf(t *testing.T, store *redisstore.ConversationStore, limit int) []string {
	t.Helper()
	entries, err := store.Read(t.Context(), "flight-1", limit)
	require.NoError(t, err)
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, entry.Text)
	}
	return lines
}

// Transcripts and outcomes arrive on their own streams, at least once and in
// either order. The pilot sees each line once, in the order it was said, and a
// short window ends with the newest answer rather than the last to arrive.
func TestTheChatShowsEachLineOnceInTheOrderItWasSaid(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewConversationStore(first, 0), redisstore.NewConversationStore(second, 0)
	ctx, start := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	assert.Empty(t, linesOf(t, a, 0))

	require.NoError(t, a.Append(ctx, "flight-1", "tx-2", said(conversation.SpeakerATC, "Taxi via Alpha.", "turn-2", start.Add(time.Second))))
	require.NoError(t, b.Append(ctx, "flight-1", "turn-2", said(conversation.SpeakerPilot, "Ready to taxi.", "turn-2", start.Add(time.Second))))
	require.NoError(t, a.Append(ctx, "flight-1", "turn-1", said(conversation.SpeakerPilot, "Radio check.", "turn-1", start)))
	require.NoError(t, b.Append(ctx, "flight-1", "tx-2", said(conversation.SpeakerATC, "Taxi via Alpha.", "turn-2", start.Add(time.Second))))

	assert.Equal(t, []string{"Radio check.", "Ready to taxi.", "Taxi via Alpha."}, linesOf(t, b, 0))
	assert.Equal(t, []string{"Taxi via Alpha."}, linesOf(t, b, 1))
}

func TestAChatKeepsOnlyItsRecentEnd(t *testing.T) {
	store := redisstore.NewConversationStore(isolatedClient(t), 0)
	start := time.Now()
	for i := range 253 {
		line := strconv.Itoa(i)
		require.NoError(t, store.Append(t.Context(), "flight-1", line,
			said(conversation.SpeakerATC, line, line, start.Add(time.Duration(i)*time.Second))))
	}
	lines := linesOf(t, store, 1000)
	require.Len(t, lines, 250)
	assert.Equal(t, "3", lines[0])
	assert.Equal(t, "252", lines[249])
}

// A pilot who pressed "new flight" opens an empty window, and what the last
// flight was told cannot arrive in it late.
func TestANewFlightsChatHoldsNothingOfTheLast(t *testing.T) {
	store := redisstore.NewConversationStore(isolatedClient(t), 0)
	ctx, pressed := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	old := said(conversation.SpeakerATC, "Taxi to the gate.", "turn-1", pressed.Add(-time.Minute))
	require.NoError(t, store.Append(ctx, "flight-1", "tx-1", old))
	require.NoError(t, store.Clear(ctx, "flight-1", pressed))
	assert.Empty(t, linesOf(t, store, 0))

	require.NoError(t, store.Append(ctx, "flight-1", "tx-1", old), "redelivered")
	require.NoError(t, store.Append(ctx, "flight-1", "tx-2",
		said(conversation.SpeakerATC, "Contact Tower.", "turn-2", pressed.Add(-time.Millisecond))), "committed just before")
	require.NoError(t, store.Append(ctx, "flight-1", "tx-3",
		said(conversation.SpeakerATC, "Cleared to Toronto.", "turn-3", pressed)))
	assert.Equal(t, []string{"Cleared to Toronto."}, linesOf(t, store, 0))
}

func TestALineNeedsAFlightAnIdentityAndWords(t *testing.T) {
	store := redisstore.NewConversationStore(isolatedClient(t), 0)
	line := said(conversation.SpeakerATC, "Roger.", "turn-1", time.Now())
	assert.Error(t, store.Append(t.Context(), " ", "tx-1", line))
	assert.Error(t, store.Append(t.Context(), "flight-1", " ", line), "with no identity a redelivery cannot be told from it")
	line.Text = ""
	assert.Error(t, store.Append(t.Context(), "flight-1", "tx-1", line))
	assert.Empty(t, linesOf(t, store, 0))

	_, err := store.Read(t.Context(), "", 0)
	assert.Error(t, err)
	assert.Error(t, store.Clear(t.Context(), "", time.Now()))
}

// The end of a session travels on its own stream, so the new flight's first
// call can be recorded before it, or it can be delivered twice. Neither costs
// the pilot what they have said since.
func TestAnEndHeardLateLeavesTheNewFlightsLines(t *testing.T) {
	store := redisstore.NewConversationStore(isolatedClient(t), 0)
	ctx, pressed := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, store.Append(ctx, "flight-1", "tx-1",
		said(conversation.SpeakerATC, "Taxi to the gate.", "turn-1", pressed.Add(-time.Minute))))
	require.NoError(t, store.Append(ctx, "flight-1", "turn-2",
		said(conversation.SpeakerPilot, "Request clearance.", "turn-2", pressed.Add(time.Minute))))

	for range 2 {
		require.NoError(t, store.Clear(ctx, "flight-1", pressed))
		assert.Equal(t, []string{"Request clearance."}, linesOf(t, store, 0))
	}
}

// Ends delivered out of order leave the newest flight's mark standing.
func TestAnOlderEndDoesNotLetTheLastFlightBackIn(t *testing.T) {
	store := redisstore.NewConversationStore(isolatedClient(t), 0)
	ctx, pressed := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, store.Clear(ctx, "flight-1", pressed))
	require.NoError(t, store.Clear(ctx, "flight-1", pressed.Add(-time.Hour)))

	require.NoError(t, store.Append(ctx, "flight-1", "tx-1",
		said(conversation.SpeakerATC, "Taxi to the gate.", "turn-1", pressed.Add(-time.Minute))))
	assert.Empty(t, linesOf(t, store, 0))
}
