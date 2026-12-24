package event_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// A rollout puts two versions of this code on the same streams for as long as
// it takes to restart a fleet. These pin the two halves of the rule that makes
// that safe.

// The additive half. A newer console adds a field; an older one has to keep
// working, which means reading the message and ignoring the part it has no use
// for rather than refusing it.
func TestAnOlderConsoleReadsANewerConsolesMessage(t *testing.T) {
	published, err := event.New("turn-1", event.TypeTurnCompleted, time.Now(), map[string]any{
		"text":       "ground, november one two three",
		"confidence": 0.94,
		// The field this build has never heard of.
		"speaker_language": "en-CA",
	})
	require.NoError(t, err)
	assert.Equal(t, event.SchemaVersionV1, published.SchemaVersion,
		"adding a field is not a version change, or every rollout dead-letters a facility")

	// What the older console decodes into.
	var read struct {
		Text       string  `json:"text"`
		Confidence float64 `json:"confidence"`
	}
	require.NoError(t, json.Unmarshal(published.Payload, &read))
	assert.Equal(t, "ground, november one two three", read.Text)
	assert.InDelta(t, 0.94, read.Confidence, 0.001)

	// And what it passes on — a dead letter carries the payload through whole,
	// so the field it could not use is still there for whoever can.
	assert.Contains(t, string(published.Payload), "speaker_language")
}

// The other half. A version this build does not know is not guessed at, and the
// refusal says which of the two things went wrong, because they call for
// opposite responses: finish the rollout, or go and look at a corrupt message.
func TestAMessageFromANewerFleetSaysSo(t *testing.T) {
	assert.True(t, event.SchemaAhead(event.SchemaVersionV1+1))
	assert.False(t, event.SchemaAhead(event.SchemaVersionV1))
	assert.False(t, event.SchemaAhead(0))

	ahead := event.UnsupportedSchema("transcript", event.SchemaVersionV1+1)
	require.Error(t, ahead)
	assert.Contains(t, ahead.Error(), "newer console")

	nonsense := event.UnsupportedSchema("transcript", 0)
	require.Error(t, nonsense)
	assert.NotContains(t, nonsense.Error(), "newer console")
}
