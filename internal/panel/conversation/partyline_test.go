package conversation_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

const ground contract.FrequencyHz = 121900000

type listening []flight.Record

func (l listening) List(context.Context) ([]flight.Record, error) { return l, nil }

// Two aircraft on Ground, one on Tower, one gone.
func onTheFrequency(now time.Time) listening {
	tuned := func(id, callsign string, channel contract.FrequencyHz, connected bool) flight.Record {
		return flight.Record{ID: id, Callsign: callsign, Connected: connected,
			ActiveFrequencyHz: channel, ObservedAt: now}
	}
	return listening{
		tuned("flight-1", "DAL114", ground, true),
		tuned("flight-2", "AC21", ground, true),
		tuned("flight-3", "WJA22", 118700000, true),
		tuned("flight-4", "ACA9", ground, false),
	}
}

func saidOn(t *testing.T, text string, channel contract.FrequencyHz, at time.Time) event.Delivery {
	t.Helper()
	envelope, err := event.New("turn-1:stt-completed", event.TypeTurnCompleted, at, turn.Completed{
		TurnID: "turn-1", Source: turn.SourceTyped, FlightID: "flight-1", Ordinal: 1, CompletedAt: at,
		Radio:      turn.RadioCapture{FrequencyHz: channel},
		Transcript: turn.Transcript{Text: text, Confidence: 1, Provider: "pilot", Model: "typed"},
	})
	require.NoError(t, err)
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

func spokenOn(t *testing.T, text string, channel contract.FrequencyHz, at time.Time) event.Delivery {
	t.Helper()
	envelope, err := event.New("tx-1:outcome", event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		Role: contract.RoleGround, FlightID: "flight-1",
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: "tx-1", Role: contract.RoleGround, Text: text, FrequencyHz: channel,
		}},
	})
	require.NoError(t, err)
	return event.Delivery{EntryID: "2-0", Event: envelope}
}

// A real frequency is a party line: the pilot calling Ground and Ground's
// answer are heard by every other aircraft tuned to it, and nobody else. With
// two pilots at CYYZ neither ever saw the other's exchanges.
func TestWhatIsSaidOnAFrequencyIsHeardByEveryoneTunedToIt(t *testing.T) {
	record, streams := newRecord(t)
	now := time.Now().UTC()
	w := worker(t, record, streams, onTheFrequency(now))

	require.NoError(t, w.Process(t.Context(), turn.CompletedStream,
		saidOn(t, "Pearson ground, Delta 114, ready to taxi", ground, now)))
	require.NoError(t, w.Process(t.Context(), "atc:outcomes:ground",
		spokenOn(t, "Delta one fourteen, taxi to runway two three via Alpha", ground, now.Add(time.Second))))

	mine, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, mine, 2)
	assert.False(t, mine[0].Overheard, "the pilot's own exchange is their own")

	heard, err := record.Read(t.Context(), "flight-2", 0)
	require.NoError(t, err)
	require.Len(t, heard, 2)
	assert.True(t, heard[0].Overheard)
	assert.Equal(t, conversation.SpeakerPilot, heard[0].Kind)
	assert.Equal(t, contract.Role("DAL114"), heard[0].SpokenBy, "labelled with who said it")
	assert.True(t, heard[1].Overheard)
	assert.Equal(t, conversation.SpeakerATC, heard[1].Kind)
	assert.Equal(t, "DAL114", heard[1].AddressedTo, "and who it was for")
	assert.Equal(t, contract.RoleGround, heard[1].SpokenBy)

	for _, elsewhere := range []string{"flight-3", "flight-4"} {
		nothing, err := record.Read(t.Context(), elsewhere, 0)
		require.NoError(t, err)
		assert.Empty(t, nothing, elsewhere+" is on another frequency or not connected")
	}
}

// Datalink is not on the air. Neither the request nor the answer is anybody
// else's to read, and both are still in the pilot's own record.
func TestWhatIsSentByDatalinkIsHeardByNobodyElse(t *testing.T) {
	record, streams := newRecord(t)
	now := time.Now().UTC()
	w := worker(t, record, streams, onTheFrequency(now))

	request, err := event.New("turn-1:stt-completed", event.TypeTurnCompleted, now, turn.Completed{
		TurnID: "turn-1", Source: turn.SourceMenu, Selection: "clearance", FlightID: "flight-1", Ordinal: 1, CompletedAt: now,
		Radio:      turn.RadioCapture{FrequencyHz: ground},
		Transcript: turn.Transcript{Text: "request clearance", Confidence: 1, Provider: "pilot", Model: "menu", Datalink: true},
	})
	require.NoError(t, err)
	require.NoError(t, w.Process(t.Context(), turn.CompletedStream, event.Delivery{EntryID: "1-0", Event: request}))
	answer, err := event.New("tx-1:outcome", event.TypeControllerOutcome, now.Add(time.Second), atcruntime.OutcomeEvent{
		Role: contract.RoleDelivery, FlightID: "flight-1",
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: "tx-1", Role: contract.RoleDelivery, Text: "cleared to CYYZ", FrequencyHz: ground, Datalink: true,
		}},
	})
	require.NoError(t, err)
	require.NoError(t, w.Process(t.Context(), transmission.AiredStream, event.Delivery{EntryID: "2-0", Event: answer}))

	mine, err := record.Read(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	require.Len(t, mine, 2)
	assert.Equal(t, ground, mine[1].FrequencyHz)
	other, err := record.Read(t.Context(), "flight-2", 0)
	require.NoError(t, err)
	assert.Empty(t, other)
	shown, _ := pushed(t, streams, "flight-2")
	assert.Empty(t, shown)
}
