package event_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// During a rollout two versions of this code read the same streams. These tests
// pin the two halves of the rule that makes that safe (envelope.go).

// The additive half: when a newer console adds a field, an older one reads the
// message and ignores the field rather than refusing the message.
func TestAnOlderConsoleReadsANewerConsolesMessage(t *testing.T) {
	published, err := event.New("turn-1", event.TypeTurnCompleted, time.Now(), map[string]any{
		"text":       "ground, november one two three",
		"confidence": 0.94,
		// A field this build does not know.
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

	// A dead letter carries the payload through whole, so the field it could
	// not use is still there for a console that can.
	assert.Contains(t, string(published.Payload), "speaker_language")
}

// The other half: a version this build does not know is refused, and the error
// says whether the console is behind or the message is corrupt, because they
// call for opposite responses.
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
