package panel_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// chat is a radio record with nothing in it, or one that cannot be read.
type chat struct{ err error }

func (*chat) Append(context.Context, string, string, conversation.Entry) error { return nil }
func (*chat) Clear(context.Context, string, time.Time) error                   { return nil }
func (c *chat) Read(context.Context, string, int) ([]conversation.Entry, error) {
	return nil, c.err
}

// The chat window is this flight's own record, oldest first, and no longer than
// the page asked for.
func TestTheChatWindowReadsWhatWasSaidToThisPilot(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	record := redisstore.NewConversationStore(f.redis, 0)
	f.refuse(t, panel.WorkerConfig{Conversation: record}, nil)
	at := time.Now().UTC()
	for i, line := range []struct{ flight, kind, text string }{
		{"flight-1", conversation.SpeakerPilot, "radio check"},
		{"flight-1", conversation.SpeakerATC, "readable"},
		{"flight-2", conversation.SpeakerPilot, "somebody else's"},
		{"flight-1", conversation.SpeakerPilot, "request taxi"},
	} {
		require.NoError(t, record.Append(t.Context(), line.flight, line.text, conversation.Entry{
			Kind: line.kind, Text: line.text, At: at.Add(time.Duration(i) * time.Second)}))
	}
	for payload, want := range map[string][]string{
		``:            {"radio check", "readable", "request taxi"},
		`{"limit":2}`: {"readable", "request taxi"},
	} {
		answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionCommLog, Payload: json.RawMessage(payload)})
		require.True(t, answer.OK, answer.Error)
		var entries []conversation.Entry
		require.NoError(t, json.Unmarshal(answer.Payload, &entries))
		var said []string
		for _, entry := range entries {
			said = append(said, entry.Text)
		}
		assert.Equal(t, want, said)
	}
}

// The page draws a list. Nothing said yet is an empty one, a record that cannot
// be read is a refusal, and neither is mistaken for the other.
func TestAnEmptyChatIsNotAnUnreadableOne(t *testing.T) {
	ask := gateway.PanelRequest{RequestID: 1, Action: panel.ActionCommLog}

	answer := newFacility(t, panel.WorkerConfig{Conversation: &chat{}}).ask(t, ask)
	require.True(t, answer.OK, answer.Error)
	assert.JSONEq(t, `[]`, string(answer.Payload))

	answer = newFacility(t, panel.WorkerConfig{Conversation: &chat{err: errDown}}).ask(t, ask)
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "could not be read")

	answer = newFacility(t, panel.WorkerConfig{}).ask(t, ask)
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "not keeping the radio record")
}
