package answer_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var phone = answer.Tool{Name: "ask_position", Async: true, Detail: "phone the arrival position",
	Params: []answer.Param{{Name: "position", Values: []string{"destination_approach"}}, {Name: "question"}}}

func asking(question string) contract.ModelResponse {
	return call("ask_position", map[string]any{"position": "destination_approach", "question": question})
}

// A tool that waits stops the conversation and hands it back, with the call
// pending, to be carried on when the answer comes.
func TestAWaitingToolStopsTheConversationAndResumesWithTheAnswer(t *testing.T) {
	model := &scripted{turns: []contract.ModelResponse{asking("any holding expected?")}}
	request := answer.OpenRequest{Model: model, Role: contract.RoleCenter, Tools: []answer.Tool{phone},
		Said: "is Ottawa holding?", Wanted: "holding at Ottawa", ID: "turn-1", Callsign: []string{"ACA255"}}
	first, err := answer.Open(context.Background(), request)
	require.NoError(t, err)
	require.NotNil(t, first.Waiting, "stopped on the call")
	assert.False(t, first.Said())
	pending := first.Waiting.Pending
	require.NotNil(t, pending)
	assert.Equal(t, "ask_position", pending.Tool)
	assert.Equal(t, "any holding expected?", pending.Args["question"])
	assert.Equal(t, "turn-1:call:1", pending.ID)

	// Kept in the role's state between activations, as plain data.
	kept, err := json.Marshal(first.Waiting)
	require.NoError(t, err)
	var state answer.OpenState
	require.NoError(t, json.Unmarshal(kept, &state))

	model.turns = []contract.ModelResponse{say(`{"say":"Ottawa expects 10 minutes of holding.","confidence":0.9}`)}
	resumed, err := answer.Resume(context.Background(), request, state, "arrival_delay: 10 minutes of holding", true)
	require.NoError(t, err)
	require.True(t, resumed.Said(), resumed.Refused)
	assert.Equal(t, "Ottawa expects 10 minutes of holding.", resumed.Sentence, "grounded on the reply")
	conversation := model.sent[len(model.sent)-1].Conversation
	last := conversation.Messages[len(conversation.Messages)-1]
	assert.Equal(t, "tool", last.Role)
	assert.Equal(t, "arrival_delay: 10 minutes of holding", last.Content)
	assert.Equal(t, "turn-1:open:2", model.sent[len(model.sent)-1].ID, "the same conversation, the next round")
}

// No reply is said to the model as no answer, and a number it never got is not
// one it can say.
func TestAWaitingToolWithNoReplyIsNoAnswer(t *testing.T) {
	model := &scripted{turns: []contract.ModelResponse{asking("any holding expected?")}}
	request := answer.OpenRequest{Model: model, Role: contract.RoleCenter, Tools: []answer.Tool{phone},
		Said: "is Ottawa holding?", ID: "turn-1"}
	first, err := answer.Open(context.Background(), request)
	require.NoError(t, err)
	model.turns = []contract.ModelResponse{say(`{"say":"Ottawa expects 10 minutes of holding.","confidence":0.9}`)}
	resumed, err := answer.Resume(context.Background(), request, *first.Waiting, "", false)
	require.NoError(t, err)
	assert.False(t, resumed.Said())
	assert.Equal(t, "ungrounded_number:10", resumed.Refused)
	conversation := model.sent[len(model.sent)-1].Conversation
	assert.Equal(t, "no answer", conversation.Messages[len(conversation.Messages)-1].Content)
}

func TestOneWaitingCallAtATime(t *testing.T) {
	model := &scripted{turns: []contract.ModelResponse{{ToolCalls: []contract.ModelToolCall{
		{Name: "ask_position", Arguments: map[string]any{"position": "destination_approach", "question": "holding?"}},
		{Name: "ask_position", Arguments: map[string]any{"position": "destination_approach", "question": "runway?"}},
	}}}}
	first, err := answer.Open(context.Background(), answer.OpenRequest{Model: model, Role: contract.RoleCenter,
		Tools: []answer.Tool{phone}, Said: "holding and runway at Ottawa?", ID: "turn-1"})
	require.NoError(t, err)
	require.NotNil(t, first.Waiting)
	assert.Equal(t, "holding?", first.Waiting.Pending.Args["question"])
	last := first.Waiting.Messages[len(first.Waiting.Messages)-1]
	assert.Contains(t, last.Content, "one call that has to wait at a time")
}

func TestResumingNothingIsAnError(t *testing.T) {
	_, err := answer.Resume(context.Background(), answer.OpenRequest{Model: &scripted{}, Role: contract.RoleCenter,
		Tools: []answer.Tool{phone}}, answer.OpenState{ID: "turn-1"}, "x", true)
	assert.Error(t, err)
}
