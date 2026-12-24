package llm

import (
	"context"
	"fmt"
	"strings"
)

// The providers a console can be pointed at.
const (
	ProviderOllama  = "ollama"
	ProviderCodex   = "codex"
	ProviderCopilot = "copilot"
)

// DefaultOllamaModel is the model the controllers' prompts are measured on.
const DefaultOllamaModel = "qwen4:35b-a3b-q4_K_M"

// BackendConfig says which provider to ask, and for which model.
type BackendConfig struct {
	// Provider is one of the names above; empty is Ollama.
	Provider string
	// URL is Ollama's. A CLI is found on PATH and reaches its own service.
	URL string
	// Model is required by Ollama. A CLI given none uses its own default.
	Model string
}

// Backend is everything a console asks of the provider behind its model.
type Backend interface {
	Provider
	Conversant
	// Ready asks the model one small question, so a provider that is absent,
	// logged out or missing the model is known before a pilot is waiting on it,
	// and one that loads its model has loaded it.
	Ready(context.Context) error
}

// Open starts the configured provider and waits until it has answered once.
func Open(ctx context.Context, cfg BackendConfig) (Backend, error) {
	backend, err := choose(cfg)
	if err != nil {
		return nil, err
	}
	if err := backend.Ready(ctx); err != nil {
		return nil, err
	}
	return backend, nil
}

func choose(cfg BackendConfig) (Backend, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "", ProviderOllama:
		return NewOllama(OllamaConfig{URL: cfg.URL, Model: cfg.Model})
	case ProviderCodex:
		return NewCodex(CLIConfig{Model: cfg.Model})
	case ProviderCopilot:
		return NewCopilot(CLIConfig{Model: cfg.Model})
	default:
		return nil, fmt.Errorf("llm: unknown provider %q: use %s, %s or %s",
			cfg.Provider, ProviderOllama, ProviderCodex, ProviderCopilot)
	}
}
