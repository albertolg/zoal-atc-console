package llm

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ProviderResult is one raw provider completion.
type ProviderResult struct {
	Text  string
	Raw   string
	Model string
	// ToolCalls and Thinking are a conversation turn's, from Chat.
	ToolCalls []contract.ModelToolCall
	Thinking  string
}

// Conversant is a provider that can hold a conversation with tools. It is
// optional: the service refuses a conversation for a provider without it
// rather than flattening one into a prompt. How a provider carries the turns is
// its own: Ollama has an endpoint for them, and a CLI writes them out.
type Conversant interface {
	Chat(context.Context, contract.ModelTask, contract.ModelConversation) (ProviderResult, error)
}

// Provider is the replaceable mechanics boundary behind the model service.
type Provider interface {
	Name() string
	Generate(context.Context, contract.ModelTask, string) (ProviderResult, error)
}

// Cache arbitrates one canonical completion across retries and instances.
type Cache interface {
	Load(context.Context, string) (contract.ModelResponse, bool, error)
	SaveIfAbsent(context.Context, string, contract.ModelResponse) (contract.ModelResponse, error)
}
