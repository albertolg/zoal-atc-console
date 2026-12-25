package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ModelTask identifies the kind of language work requested by a controller.
// It does not grant authority: a controller still applies deterministic policy
// to the returned judgement before producing any radio effect.
type ModelTask string

const (
	ModelTaskJudge    ModelTask = "judge"
	ModelTaskGenerate ModelTask = "generate"
	// ModelTaskReadback asks whether a transmission repeats an instruction.
	// Every controller asks it in the same words. It is separate from the judge
	// because it compares two texts and uses no role vocabulary, and so that
	// diagnostics can tell the two apart.
	ModelTaskReadback ModelTask = "readback"
	// ModelTaskAnswer is the second question a role asks about a transmission
	// it heard but could not classify: of the facts this position holds, which
	// one were they asking for? It is given an enumeration of keys and returns
	// keys from it, with no role vocabulary. One turn may produce both a judge
	// call and this one, so diagnostics need to tell them apart.
	//
	// It runs with hidden reasoning, which a judge call disables because
	// reasoning can use up a bounded response and leave no JSON. Choosing the
	// right fact needs it: without reasoning a model confuses close ones, such
	// as the assigned level and the transition altitude. It takes seconds, so a
	// role stands the pilot by and answers on a later activation instead of
	// holding the frequency open.
	ModelTaskAnswer ModelTask = "answer"
	// ModelTaskSector reads the names a field published its own positions
	// under, such as Ground South, Ground North and Ground Center, and says
	// which of them works an aircraft in a named part of the aerodrome. It
	// involves no transmission and no role vocabulary, so routing asks it
	// rather than each controller.
	//
	// It is decoded like a judgement: small, JSON, and with reasoning off,
	// because a controller is composing a transmission while it waits.
	ModelTaskSector ModelTask = "sector"
	// ModelTaskExplain follows an answer that placed a pilot's request on no
	// fact this position holds: of the things this position can tell a pilot
	// to do instead, which one fits what they wanted?
	//
	// It is its own task because it chooses among next steps rather than facts,
	// and is given more than the transmission: the aircraft's state, its filed
	// plan and the last few exchanges. Like the answer it returns a key and
	// nothing a radio could say. Unlike the answer it does not reason, because
	// the pilot has already waited out one reasoning call.
	ModelTaskExplain ModelTask = "explain"
	// ModelTaskLookup is the open second tier (docs/architecture/lookups.md):
	// asked only after the catalogue found nothing and the explanation said
	// the question could be looked up, it is a conversation in which the model
	// calls read-only tools and then writes one sentence. It reasons, and is
	// bounded by the role's deadline rather than a token budget, like the
	// answer.
	ModelTaskLookup ModelTask = "lookup"
)

func (t ModelTask) Validate() error {
	switch t {
	case ModelTaskJudge, ModelTaskGenerate, ModelTaskReadback, ModelTaskAnswer, ModelTaskSector,
		ModelTaskExplain, ModelTaskLookup:
		return nil
	default:
		return fmt.Errorf("atc contract: unknown model task %q", t)
	}
}

// ModelRequest is the provider-neutral language-model boundary available to a
// self-contained controller. Prompt construction, examples and response schema
// belong to the requesting role package.
type ModelRequest struct {
	ID            string    `json:"id"`
	Role          Role      `json:"role"`
	Task          ModelTask `json:"task"`
	PromptVersion string    `json:"prompt_version"`
	Prompt        string    `json:"prompt"`
	Transcript    string    `json:"transcript,omitempty"`
	// Conversation is a request made of turns and tools rather than one
	// prompt. Prompt is then the conversation's canonical encoding, so the
	// fingerprint that makes a completion recoverable covers every turn.
	Conversation *ModelConversation `json:"conversation,omitempty"`
}

// ModelConversation is the turns so far and the tools the model may call.
type ModelConversation struct {
	Messages []ModelMessage `json:"messages"`
	Tools    []ModelTool    `json:"tools,omitempty"`
}

// ModelMessage is one turn. An assistant turn is carried back whole, its
// thinking with its tool calls, because a model handed a tool's result without
// the reasoning that asked for it looks again or says nothing.
type ModelMessage struct {
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Thinking  string          `json:"thinking,omitempty"`
	ToolCalls []ModelToolCall `json:"tool_calls,omitempty"`
	ToolName  string          `json:"tool_name,omitempty"`
}

// ModelTool is one tool the model may call, described in JSON Schema.
type ModelTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ModelToolCall is one call the model made.
type ModelToolCall struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

func (r *ModelRequest) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("atc contract: model request id is required")
	}
	if err := r.Role.Validate(); err != nil {
		return err
	}
	if err := r.Task.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.PromptVersion) == "" {
		return fmt.Errorf("atc contract: model prompt version is required")
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return fmt.Errorf("atc contract: model prompt is required")
	}
	return nil
}

// ModelResponse is the canonical result shared across console retries and
// instances. Text is the provider's response body; Raw is retained for the
// rotating debug log when the provider supplies additional diagnostics.
type ModelResponse struct {
	RequestID     string    `json:"request_id"`
	Task          ModelTask `json:"task"`
	Text          string    `json:"text"`
	Raw           string    `json:"raw,omitempty"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	PromptSHA256  string    `json:"prompt_sha256"`
	CompletedAt   time.Time `json:"completed_at"`
	LatencyMillis int64     `json:"latency_millis"`
	// ToolCalls and Thinking are a conversation's turn: the calls the model
	// made, and the reasoning that made them, to be sent back with their
	// results.
	ToolCalls []ModelToolCall `json:"tool_calls,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
}

func (r *ModelResponse) Validate() error {
	if strings.TrimSpace(r.RequestID) == "" {
		return fmt.Errorf("atc contract: model response request id is required")
	}
	if err := r.Task.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.Text) == "" && len(r.ToolCalls) == 0 {
		return fmt.Errorf("atc contract: model response text is required")
	}
	if strings.TrimSpace(r.Provider) == "" || strings.TrimSpace(r.Model) == "" {
		return fmt.Errorf("atc contract: model response provider and model are required")
	}
	if len(r.PromptSHA256) != 64 {
		return fmt.Errorf("atc contract: model response prompt hash is invalid")
	}
	if r.CompletedAt.IsZero() {
		return fmt.Errorf("atc contract: model response completion time is required")
	}
	if r.LatencyMillis < 0 {
		return fmt.Errorf("atc contract: model response latency cannot be negative")
	}
	return nil
}

// LanguageModel is the only model port visible to controller packages.
type LanguageModel interface {
	Invoke(context.Context, ModelRequest) (ModelResponse, error)
}

// LanguageModelFunc adapts a function for tests and small compositions.
type LanguageModelFunc func(context.Context, ModelRequest) (ModelResponse, error)

func (f LanguageModelFunc) Invoke(ctx context.Context, request ModelRequest) (ModelResponse, error) {
	return f(ctx, request)
}
