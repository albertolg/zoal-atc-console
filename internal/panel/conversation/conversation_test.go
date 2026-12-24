package conversation_test

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func newRecord(t *testing.T) (*redisstore.ConversationStore, *redisstore.Streams) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewConversationStore(client, 0), redisstore.NewStreams(client)
}

func worker(t *testing.T, record conversation.Log, streams *redisstore.Streams, listeners ...conversation.Listeners) *conversation.Worker {
	t.Helper()
	cfg := conversation.WorkerConfig{Consumer: "test"}
	if len(listeners) > 0 {
		cfg.Listeners = listeners[0]
	}
	w, err := conversation.NewWorker(record, streams, cfg,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	return w
}

func said(t *testing.T, turnID, text string, at time.Time) event.Delivery {
	t.Helper()
	envelope, err := event.New(turnID+":stt-completed", event.TypeTurnCompleted, at, turn.Completed{
		TurnID: turnID, Source: turn.SourceTyped, FlightID: "flight-1", Ordinal: 1,
		CompletedAt: at,
		Transcript: turn.Transcript{
			Text: text, Confidence: 1, Provider: "pilot", Model: "typed",
		},
	})
	require.NoError(t, err)
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

func spoken(t *testing.T, id, text string, at time.Time) event.Delivery {
	t.Helper()
	envelope, err := event.New(id+":outcome", event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		Role: contract.RoleGround, FlightID: "flight-1",
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: id, Role: contract.RoleGround, Text: text,
		}},
	})
	require.NoError(t, err)
	// Routing uses the pilot turn as the correlation ID, and the controller
	// outcome preserves it. Keep the direct worker fixture faithful to that
	// chain so the two independent streams can be ordered as one exchange.
	envelope.CorrelationID = id
	return event.Delivery{EntryID: "2-0", Event: envelope}
}

// A radio has no scrollback. This is the record that gives it one, and it holds
// both sides in the order they happened.
func TestTheRecordHoldsBothSidesInOrder(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	start := time.Now().UTC()

	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-1", "ready to taxi", start)))
	require.NoError(t, w.Process(t.Context(),
		transmission.AiredStream,
		spoken(t, "tx-1", "taxi runway two five via alpha", start.Add(2*time.Second))))

	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, conversation.SpeakerPilot, entries[0].Kind)
	assert.Equal(t, "ready to taxi", entries[0].Text)
	assert.Equal(t, conversation.SpeakerATC, entries[1].Kind)
	assert.Equal(t, contract.RoleGround, entries[1].SpokenBy, "which position said it")
}

func TestChronologicalOrdersOneTurnsIndependentStreams(t *testing.T) {
	at := time.Now().UTC()
	input := conversation.Entry{
		Kind: conversation.SpeakerPilot, Text: "radio check", At: at, TurnID: "turn-1",
	}
	answer := conversation.Entry{
		Kind: conversation.SpeakerATC, Text: "you are readable", At: at, TurnID: "turn-1",
	}

	ordered := conversation.Chronological([]conversation.Entry{answer, input})
	require.Len(t, ordered, 2)
	assert.Equal(t, conversation.SpeakerPilot, ordered[0].Kind)
	assert.Equal(t, conversation.SpeakerATC, ordered[1].Kind)
}

func TestChronologicalDoesNotMutateTheProjectionBuffer(t *testing.T) {
	at := time.Now().UTC()
	entries := []conversation.Entry{
		{Kind: conversation.SpeakerATC, Text: "answer", At: at, TurnID: "turn-1"},
		{Kind: conversation.SpeakerPilot, Text: "question", At: at, TurnID: "turn-1"},
	}

	_ = conversation.Chronological(entries)
	assert.Equal(t, conversation.SpeakerATC, entries[0].Kind)
}

func TestTheRecordOrdersAControllerOutcomeThatArrivedFirst(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	at := time.Now().UTC()

	// These live on independent streams. Scheduling is allowed to deliver the
	// answer first even though the two events describe one causal turn.
	require.NoError(t, w.Process(t.Context(),
		transmission.AiredStream,
		spoken(t, "turn-1", "you are readable", at)))
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream,
		said(t, "turn-1", "radio check", at)))

	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, conversation.SpeakerPilot, entries[0].Kind)
	assert.Equal(t, conversation.SpeakerATC, entries[1].Kind)

	latest, err := record.Read(t.Context(), "flight-1", 1)
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, conversation.SpeakerATC, latest[0].Kind,
		"the limit applies after causal ordering, not worker arrival")
}

// Every stream in this console delivers at least once, and a pilot reading
// their taxi route twice has no way to tell a duplicate from a repetition.
func TestAReplayedTurnIsNotASecondLine(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	at := time.Now().UTC()

	for range 3 {
		require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-1", "ready to taxi", at)))
	}
	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the same turn, delivered three times, is one thing said once")
}

// A controller that decided to say nothing is the common case, and there is
// nothing to write down about it.
func TestSilenceIsNotALine(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	at := time.Now().UTC()

	envelope, err := event.New("quiet:outcome", event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		Role: contract.RoleGround, FlightID: "flight-1", Outcome: contract.Outcome{},
	})
	require.NoError(t, err)
	require.NoError(t, w.Process(t.Context(),
		transmission.AiredStream,
		event.Delivery{EntryID: "3-0", Event: envelope}))

	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// A turn the transcriber found no words in is the pilot keying up and saying
// nothing. There is no line to show them.
func TestATurnWithNoWordsInItIsNotALine(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	at := time.Now().UTC()

	envelope, err := event.New("blank:stt-completed", event.TypeTurnCompleted, at, turn.Completed{
		TurnID: "blank", Source: turn.SourceTyped, FlightID: "flight-1", Ordinal: 1, CompletedAt: at,
		Transcript: turn.Transcript{NoSpeech: true, Confidence: 0.2, Provider: "test", Model: "fixed"},
	})
	require.NoError(t, err)
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream,
		event.Delivery{EntryID: "4-0", Event: envelope}))

	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// One flight's record is one flight's. A pilot is entitled to what was said to
// them, and another aircraft's clearance is a different feature.
func TestOneFlightsRecordIsItsOwn(t *testing.T) {
	record, _ := newRecord(t)
	at := time.Now().UTC()

	require.NoError(t, record.Append(t.Context(), "flight-1", "a", conversation.Entry{
		Kind: conversation.SpeakerPilot, Text: "mine", At: at,
	}))
	require.NoError(t, record.Append(t.Context(), "flight-2", "b", conversation.Entry{
		Kind: conversation.SpeakerPilot, Text: "theirs", At: at,
	}))

	mine, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, "mine", mine[0].Text)
}

// A pilot who never said anything has an empty record rather than an error, and
// an empty list rather than nothing at all.
func TestAFlightWithNothingSaidReadsEmpty(t *testing.T) {
	record, _ := newRecord(t)
	entries, err := record.Read(t.Context(), "flight-quiet", 0)
	require.NoError(t, err)
	assert.NotNil(t, entries)
	assert.Empty(t, entries)
}

// A long flight says a great deal, and the panel renders the recent end of it.
func TestTheRecordIsBoundedAtTheOldEnd(t *testing.T) {
	record, _ := newRecord(t)
	at := time.Now().UTC()

	for i := range 300 {
		require.NoError(t, record.Append(t.Context(), "flight-1", fmt.Sprintf("line-%d", i),
			conversation.Entry{Kind: conversation.SpeakerPilot, Text: "line", At: at}))
	}
	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(entries), 250)
	assert.NotEmpty(t, entries)
}

func TestNobodySpeaksOnARadioExceptTheseTwo(t *testing.T) {
	require.Error(t, (&conversation.Entry{Kind: "dispatcher", Text: "hi", At: time.Now()}).Validate())
	require.Error(t, (&conversation.Entry{Kind: conversation.SpeakerATC, Text: "  ", At: time.Now()}).Validate())
	require.Error(t, (&conversation.Entry{Kind: conversation.SpeakerATC, Text: "hi"}).Validate())
	require.NoError(t, (&conversation.Entry{
		Kind: conversation.SpeakerATC, Text: "hi", At: time.Now(),
	}).Validate())
}

func sessionEnded(t *testing.T, at time.Time) event.Delivery {
	t.Helper()
	envelope, err := event.New("flight-1:session-ended:1", event.TypeFlightSessionEnded, at,
		flight.SessionEnded{FlightID: "flight-1", Reason: "pilot_ended", At: at})
	require.NoError(t, err)
	return event.Delivery{EntryID: "3-0", Event: envelope}
}

// "New flight" starts the chat again. A console knows a flight by its plugin
// installation, so the next journey arrives under the same flight ID, and the
// chat window opened on the last flight's clearance.
func TestANewFlightStartsTheRecordAgain(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	start := time.Now().UTC()
	ended := start.Add(time.Minute)

	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-1", "ready to taxi", start)))
	require.NoError(t, w.Process(t.Context(), flight.SessionEndedStream, sessionEnded(t, ended)))

	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Empty(t, entries, "the last flight is gone")

	// An answer from the old flight, processed only now, is not the new
	// flight's first line.
	require.NoError(t, w.Process(t.Context(), transmission.AiredStream,
		spoken(t, "tx-late", "taxi runway two five via alpha", start.Add(30*time.Second))))
	// And a redelivery of what was already recorded does not bring it back.
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-1", "ready to taxi", start)))

	require.NoError(t, w.Process(t.Context(), turn.CompletedStream,
		said(t, "turn-2", "ready to copy", ended.Add(time.Minute))))
	entries, err = record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "ready to copy", entries[0].Text)
}
