package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// writeConversation is a conversation with tools as one prompt, for a provider
// that takes only a prompt. Each turn and each tool is a JSON object on a line
// of its own, so nothing a pilot said or a tool returned can pass for a turn
// of its own.
func writeConversation(conversation contract.ModelConversation) (string, error) {
	var out bytes.Buffer
	lines := json.NewEncoder(&out)
	lines.SetEscapeHTML(false)
	out.WriteString("Write the assistant's next turn in this conversation. Each line is one turn so far, in order.\n\n")
	for _, message := range conversation.Messages {
		if err := lines.Encode(message); err != nil {
			return "", fmt.Errorf("write turn: %w", err)
		}
	}
	if len(conversation.Tools) == 0 {
		out.WriteString("\nReply with the turn's content alone.\n")
		return out.String(), nil
	}
	out.WriteString("\nThe assistant has these tools, one on each line with its parameters in JSON Schema:\n\n")
	for _, tool := range conversation.Tools {
		if err := lines.Encode(tool); err != nil {
			return "", fmt.Errorf("write tool %s: %w", tool.Name, err)
		}
	}
	// Written out, a call competes with whatever form the conversation asks an
	// answer in, and a small model goes straight to the answer. So the choice
	// is put to it, the call first.
	out.WriteString(`
The next turn is one of two things.

A call, when it needs anything a tool can give that no result above already has. Reply with only this object, and the results will be the next turns:
{"tool_calls":[{"name":"<tool>","arguments":{"<parameter>":"<value>"}}]}

An answer, when the results above have what it needs or no tool here could. Reply with the answer alone, in the form the conversation asks for. Never answer from memory what a tool could have been asked.
`)
	return out.String(), nil
}

// readToolCalls is the calls a reply makes, none where it is the turn's
// content. A content that is itself an object has no tool_calls in it.
func readToolCalls(text string) []contract.ModelToolCall {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return nil
	}
	var turn struct {
		ToolCalls []contract.ModelToolCall `json:"tool_calls"`
	}
	if json.NewDecoder(strings.NewReader(text[start:])).Decode(&turn) != nil {
		return nil
	}
	calls := turn.ToolCalls[:0]
	for _, call := range turn.ToolCalls {
		if strings.TrimSpace(call.Name) != "" {
			calls = append(calls, call)
		}
	}
	return calls
}
