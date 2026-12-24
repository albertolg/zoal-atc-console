package turn_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

// The gateway, a typed turn and a pressed one each built this envelope for
// themselves. Every way of making a turn gives the fields they set: an ID that
// a redelivery repeats, the flight, the turn as its own correlation, and the
// moment the turn completed.
func TestEveryFinishedTurnTravelsInTheSameEnvelope(t *testing.T) {
	at := time.Date(2026, 12, 14, 18, 4, 5, 0, time.UTC)
	for name, completed := range map[string]turn.Completed{
		"spoken in the cockpit": {Source: turn.SourceAircraft, SessionID: "s-1", Sequence: 7},
		"typed":                 {Source: turn.SourceTyped},
		"pressed":               {Source: turn.SourceMenu, Selection: "taxi_departure", SelectionRole: "ground"},
	} {
		t.Run(name, func(t *testing.T) {
			completed.TurnID, completed.FlightID, completed.Ordinal, completed.CompletedAt = "turn-1", "flight-1", 3, at
			completed.Transcript = turn.Transcript{Text: "request taxi", Confidence: 1, Provider: "pilot", Model: "typed"}
			require.NoError(t, completed.Validate())

			got, err := turn.NewCompletedEnvelope(completed)
			require.NoError(t, err)

			want, err := event.New("turn-1:stt-completed", event.TypeTurnCompleted, at, completed)
			require.NoError(t, err)
			want.FlightID, want.CorrelationID = "flight-1", "turn-1"
			assert.Equal(t, want, got)
			wantBytes, err := json.Marshal(want)
			require.NoError(t, err)
			gotBytes, err := json.Marshal(got)
			require.NoError(t, err)
			assert.Equal(t, string(wantBytes), string(gotBytes), "byte for byte on the stream")
		})
	}
}
