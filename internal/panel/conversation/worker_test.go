package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

var errDown = errors.New("redis down")

// watched is an event stream that remembers what was acknowledged, and will
// not publish while it is down.
type watched struct {
	*redisstore.Streams
	down  bool
	acked []string
}

func (w *watched) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	if w.down {
		return "", errDown
	}
	return w.Streams.Publish(ctx, stream, envelope)
}

func (w *watched) Ack(ctx context.Context, stream, group string, entryIDs ...string) error {
	w.acked = append(w.acked, entryIDs...)
	return w.Streams.Ack(ctx, stream, group, entryIDs...)
}

// fullRecord cannot be written to, for one flight or for any of them.
type fullRecord struct {
	*redisstore.ConversationStore
	flightID string
}

func (r *fullRecord) Append(ctx context.Context, flightID, entryID string, entry conversation.Entry) error {
	if r.flightID == "" || r.flightID == flightID {
		return errDown
	}
	return r.ConversationStore.Append(ctx, flightID, entryID, entry)
}

func (*fullRecord) Clear(context.Context, string, time.Time) error { return errDown }

func writer(t *testing.T, record conversation.Log, stream event.Stream, cfg conversation.WorkerConfig) *conversation.Worker {
	t.Helper()
	cfg.Consumer = "test"
	w, err := conversation.NewWorker(record, stream, cfg, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return w
}

// pushed is every event on its way to one cockpit, by name, in order.
func pushed(t *testing.T, streams *redisstore.Streams, flightID string) (names []string, lines []conversation.Entry) {
	t.Helper()
	entries, err := streams.Tail(t.Context(), gateway.EgressStream(flightID), 20)
	require.NoError(t, err)
	for _, entry := range entries {
		var out gateway.Egress
		require.NoError(t, json.Unmarshal(entry.Event.Payload, &out))
		frame, err := wire.DecodeToAircraft(out.Frame)
		require.NoError(t, err)
		shown, ok := frame.(*wire.GUIEvent)
		require.True(t, ok, "expected a gui_event, got %T", frame)
		var line conversation.Entry
		require.NoError(t, json.Unmarshal(shown.Payload, &line))
		names, lines = append(names, shown.Event), append(lines, line)
	}
	return names, lines
}

// The panel never polls, so a line is pushed as it is said. The words said to a
// pilot also raise a notification; the ones they only overheard do not.
func TestALineIsShownToEveryoneWhoHeardItAndNotifiesOnlyWhoItWasFor(t *testing.T) {
	record, streams := newRecord(t)
	now := time.Now().UTC()
	w := worker(t, record, streams, onTheFrequency(now))
	require.NoError(t, w.Process(t.Context(), transmission.AiredStream,
		spokenOn(t, "Delta one fourteen, hold position", ground, now)))

	names, lines := pushed(t, streams, "flight-1")
	assert.Equal(t, []string{conversation.PanelEvent, conversation.SpokenEvent}, names)
	assert.Equal(t, lines[0], lines[1], "the notification says what the radio log does")
	assert.Equal(t, "Delta one fourteen, hold position", lines[0].Text)

	names, lines = pushed(t, streams, "flight-2")
	assert.Equal(t, []string{conversation.PanelEvent}, names)
	assert.True(t, lines[0].Overheard)
}

// A pilot who chose French reads French in the chat, both what they said and
// what they heard, and a model handed the exchange reads English.
func TestARecordInThePilotsLanguageKeepsTheEnglish(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	at := time.Now().UTC()

	call, err := event.New("turn-1:stt-completed", event.TypeTurnCompleted, at, turn.Completed{
		TurnID: "turn-1", Source: turn.SourceMenu, Selection: "taxi", FlightID: "flight-1", Ordinal: 1, CompletedAt: at,
		Transcript: turn.Transcript{Text: "request taxi", Said: "demande roulage", Confidence: 1, Provider: "pilot", Model: "menu"},
	})
	require.NoError(t, err)
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, event.Delivery{EntryID: "1-0", Event: call}))
	answer, err := event.New("tx-1:outcome", event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		Role: contract.RoleGround, FlightID: "flight-1", StationID: "CYUL_GND",
		Outcome: contract.Outcome{Transmission: &contract.Transmission{ID: "tx-1", Text: "taxi via alpha",
			Spoken: "roulez via alpha", Language: contract.LanguageFrench, FrequencyHz: ground}},
	})
	require.NoError(t, err)
	answer.CorrelationID = "turn-1"
	require.NoError(t, w.Process(t.Context(), transmission.AiredStream, event.Delivery{EntryID: "2-0", Event: answer}))

	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "demande roulage", entries[0].Text)
	assert.Equal(t, "roulez via alpha", entries[1].Text)
	assert.Equal(t, "CYUL_GND", entries[1].Station)

	recent, err := (&conversation.Exchanges{Log: record}).Recent(t.Context(), "flight-1", 5)
	require.NoError(t, err)
	assert.Equal(t, []contract.Exchange{{
		TurnID: "turn-1", At: entries[0].At, Pilot: "request taxi", Controller: "taxi via alpha",
		By: contract.RoleGround, Spoken: "roulez via alpha", Language: contract.LanguageFrench,
	}}, recent)
}

// A line that could not be written is left for another console, for the pilot
// it was said to and for whoever overheard it. A session that could not be
// cleared is too, or the next flight opens on the last one's clearance.
func TestALineThatWasNotWrittenIsLeftForAnotherConsole(t *testing.T) {
	now := time.Now().UTC()
	call := func(t *testing.T) (string, event.Delivery) {
		return turn.CompletedStream, saidOn(t, "ready to taxi", ground, now)
	}
	for name, tc := range map[string]struct {
		full      func(*redisstore.ConversationStore) conversation.Log
		listeners conversation.Listeners
		entry     func(*testing.T) (string, event.Delivery)
	}{
		"the pilot's own": {func(s *redisstore.ConversationStore) conversation.Log {
			return &fullRecord{ConversationStore: s}
		}, nil, call},
		"an overhearing pilot's": {func(s *redisstore.ConversationStore) conversation.Log {
			return &fullRecord{ConversationStore: s, flightID: "flight-2"}
		}, onTheFrequency(now), call},
		"when nobody knows who was listening": {func(s *redisstore.ConversationStore) conversation.Log {
			return s
		}, &nobodyKnown{}, call},
		"a new flight's first": {func(s *redisstore.ConversationStore) conversation.Log {
			return &fullRecord{ConversationStore: s}
		}, nil, func(t *testing.T) (string, event.Delivery) { return flight.SessionEndedStream, sessionEnded(t, now) }},
	} {
		t.Run(name, func(t *testing.T) {
			record, streams := newRecord(t)
			stream := &watched{Streams: streams}
			w := writer(t, tc.full(record), stream, conversation.WorkerConfig{Listeners: tc.listeners})
			from, delivery := tc.entry(t)
			require.ErrorIs(t, w.Process(t.Context(), from, delivery), errDown)
			assert.Empty(t, stream.acked)

			// Another console, with everything working, finishes it.
			w = writer(t, record, stream, conversation.WorkerConfig{Listeners: onTheFrequency(now)})
			require.NoError(t, w.Process(t.Context(), from, delivery))
			assert.Equal(t, []string{delivery.EntryID}, stream.acked)
			if from != turn.CompletedStream {
				return
			}
			for _, flightID := range []string{"flight-1", "flight-2"} {
				entries, err := record.Read(t.Context(), flightID, 0)
				require.NoError(t, err)
				assert.Len(t, entries, 1, "said once, however often it is written: "+flightID)
			}
		})
	}
}

// nobodyKnown cannot say who is flying.
type nobodyKnown struct{}

func (*nobodyKnown) List(context.Context) ([]flight.Record, error) { return nil, errDown }

// The record is what matters. A panel that could not be shown a line reads it
// when it next asks, so the line is kept and the queue moves on.
func TestALineThatCouldNotBeShownIsStillRecorded(t *testing.T) {
	record, streams := newRecord(t)
	stream := &watched{Streams: streams, down: true}
	w := writer(t, record, stream, conversation.WorkerConfig{})
	require.NoError(t, w.Process(t.Context(), transmission.AiredStream, spoken(t, "tx-1", "hold position", time.Now())))
	assert.Equal(t, []string{"2-0"}, stream.acked)
	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

// What is on these streams and is not a line is somebody else's to raise an
// alarm about. It is acknowledged here, and nothing is written.
func TestWhatIsNotALineIsPassedOver(t *testing.T) {
	record, streams := newRecord(t)
	stream := &watched{Streams: streams}
	w := writer(t, record, stream, conversation.WorkerConfig{})
	require.NoError(t, record.Append(t.Context(), "flight-1", "kept", conversation.Entry{
		Kind: conversation.SpeakerPilot, Text: "ready to taxi", At: time.Now()}))
	for id, tc := range map[string]struct {
		kind    event.Type
		payload string
	}{
		"1-0": {event.TypeTurnCompleted, `[]`},
		"2-0": {event.TypeControllerOutcome, `[]`},
		"3-0": {event.TypePluginTelemetry, `{"flight_id":"flight-1"}`},
		"4-0": {event.TypeFlightSessionEnded, `{"reason":"pilot_ended"}`},
		"5-0": {event.TypeFlightSessionEnded, `[]`},
	} {
		require.NoError(t, w.Process(t.Context(), turn.CompletedStream, event.Delivery{EntryID: id, Event: event.Envelope{
			ID: id, Type: tc.kind, SchemaVersion: event.SchemaVersionV1, OccurredAt: time.Now(), Payload: json.RawMessage(tc.payload)}}))
	}
	assert.ElementsMatch(t, []string{"1-0", "2-0", "3-0", "4-0", "5-0"}, stream.acked)
	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "and nobody's record is cleared")
}

// An ended session that does not say when is ended from when it was published,
// not from the beginning of time, which would clear nothing.
func TestASessionEndedAtNoTimeEndsWhenItWasPublished(t *testing.T) {
	record, streams := newRecord(t)
	w := worker(t, record, streams)
	at := time.Now().UTC()
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-1", "ready to taxi", at)))
	ended := sessionEnded(t, at.Add(time.Minute))
	ended.Event.Payload = json.RawMessage(`{"flight_id":"flight-1"}`)
	require.NoError(t, w.Process(t.Context(), flight.SessionEndedStream, ended))

	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-late", "from before", at.Add(time.Second))))
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, said(t, "turn-2", "ready to copy", at.Add(2*time.Minute))))
	entries, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "ready to copy", entries[0].Text)
}

// Run writes from every stream words arrive on, and stops without an error when
// the console does.
func TestTheRecordIsWrittenFromEveryStreamWordsArriveOn(t *testing.T) {
	record, streams := newRecord(t)
	w := writer(t, record, streams, conversation.WorkerConfig{Pace: event.Pace{ReadBlock: 30 * time.Millisecond}})
	at := time.Now().UTC()
	publish := func(stream string, delivery event.Delivery) {
		_, err := streams.Publish(t.Context(), stream, delivery.Event)
		require.NoError(t, err)
	}
	require.NoError(t, record.Append(t.Context(), "flight-1", "last-flight", conversation.Entry{
		Kind: conversation.SpeakerATC, Text: "the last flight's clearance", At: at.Add(-time.Hour)}))
	publish(flight.SessionEndedStream, sessionEnded(t, at.Add(-time.Minute)))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- w.Run(ctx) }()
	require.Eventually(t, func() bool {
		entries, err := record.Read(t.Context(), "flight-1", 0)
		return err == nil && len(entries) == 0
	}, 10*time.Second, 5*time.Millisecond, "the last flight's record is cleared")

	publish(turn.CompletedStream, said(t, "turn-1", "ready to taxi", at))
	publish(transmission.AiredStream, spoken(t, "tx-1", "taxi via alpha", at.Add(time.Second)))
	require.Eventually(t, func() bool {
		entries, err := record.Read(t.Context(), "flight-1", 0)
		return err == nil && len(entries) == 2 && entries[0].Text == "ready to taxi" && entries[1].Text == "taxi via alpha"
	}, 10*time.Second, 5*time.Millisecond)
	stop()
	assert.NoError(t, <-ended)
}

func TestAWriterNeedsARecordAStreamAndAName(t *testing.T) {
	record, streams := &redisstore.ConversationStore{}, &redisstore.Streams{}
	named := conversation.WorkerConfig{Consumer: "test"}
	_, err := conversation.NewWorker(nil, streams, named, nil)
	assert.Error(t, err)
	_, err = conversation.NewWorker(record, nil, named, nil)
	assert.Error(t, err)
	_, err = conversation.NewWorker(record, streams, conversation.WorkerConfig{Consumer: " "}, nil)
	assert.Error(t, err)
}
