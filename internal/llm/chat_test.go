package llm_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

// A conversation goes to /api/chat with its tools, reasoning on and no output
// budget, and carries each assistant turn back whole, thinking included.
func TestOllamaHoldsAConversationWithTools(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/chat", r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "qwen", "done": true, "done_reason": "stop",
			"message": map[string]any{"role": "assistant", "content": "", "thinking": "need the weather",
				"tool_calls": []map[string]any{{"function": map[string]any{"name": "field_weather",
					"arguments": map[string]any{"icao": "CYUL"}}}}}})
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "qwen"})
	require.NoError(t, err)

	result, err := provider.Chat(context.Background(), contract.ModelTaskLookup, contract.ModelConversation{
		Messages: []contract.ModelMessage{
			{Role: "user", Content: "Montreal weather"},
			{Role: "assistant", Thinking: "earlier thought", ToolCalls: []contract.ModelToolCall{{Name: "field_atis"}}},
			{Role: "tool", ToolName: "field_atis", Content: "nothing found"},
		},
		Tools: []contract.ModelTool{{Name: "field_weather", Description: "METAR", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	require.NoError(t, err)
	require.Len(t, result.ToolCalls, 1)
	assert.Equal(t, "field_weather", result.ToolCalls[0].Name)
	assert.Equal(t, "CYUL", result.ToolCalls[0].Arguments["icao"])
	assert.Equal(t, "need the weather", result.Thinking)

	assert.Equal(t, true, sent["think"])
	assert.Equal(t, float64(-1), sent["options"].(map[string]any)["num_predict"])
	messages := sent["messages"].([]any)
	assert.Equal(t, "earlier thought", messages[1].(map[string]any)["thinking"], "the turn is sent back whole")
	assert.Equal(t, "field_atis", messages[2].(map[string]any)["tool_name"])
	assert.Len(t, sent["tools"], 1)
}

// The service hands a conversation to a provider that can hold one, and a
// tool-call turn with no text is a valid completion.
func TestTheServiceCarriesAConversationAndItsToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "qwen", "done": true,
			"message": map[string]any{"role": "assistant", "tool_calls": []map[string]any{
				{"function": map[string]any{"name": "field_weather", "arguments": map[string]any{"icao": "CYOW"}}}}}})
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "qwen"})
	require.NoError(t, err)
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, nil,
		llm.ServiceConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	conversation := contract.ModelConversation{Messages: []contract.ModelMessage{{Role: "user", Content: "Ottawa weather"}}}
	encoded, _ := json.Marshal(conversation)
	response, err := service.Invoke(context.Background(), contract.ModelRequest{
		ID: "turn-1:open:1", Role: contract.RoleCenter, Task: contract.ModelTaskLookup, PromptVersion: "open-v1",
		Prompt: string(encoded), Conversation: &conversation,
	})
	require.NoError(t, err)
	require.Len(t, response.ToolCalls, 1)
	assert.Equal(t, "CYOW", response.ToolCalls[0].Arguments["icao"])
}
