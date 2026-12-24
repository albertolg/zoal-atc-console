// Package llmtest opens the model a test run was pointed at. `make test-model`,
// `make replay` and `make compare-models` name it in the environment variables
// the console reads, so a corpus can be put to any provider a console can use.
// It also puts a role's corpus to that model (Corpus): the words, the checks
// and how a turn is set up stay the role's.
package llmtest

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

// readyWithin is how long the provider has to answer its first question.
const readyWithin = time.Minute

// Config is the provider the environment names, and one developer's Ollama
// where it names none.
func Config() llm.BackendConfig {
	cfg := llm.BackendConfig{
		Provider: env("ZOAL_ATC_LLM_PROVIDER", llm.ProviderOllama),
		URL:      env("ZOAL_ATC_LLM_URL", "http://192.168.68.54:11434"),
		Model:    env("ZOAL_ATC_LLM_MODEL", ""),
	}
	if cfg.Model == "" && cfg.Provider == llm.ProviderOllama {
		cfg.Model = llm.DefaultOllamaModel
	}
	return cfg
}

// Open is that provider, ready to be asked, with every call bounded by
// perCall, and what to call it in the log.
//
// A provider that is not there fails the test rather than skipping it. These
// suites are behind a build tag and somebody asked for one, so a missing model
// is the answer to their question and not a reason to report success quietly.
func Open(t testing.TB, perCall time.Duration) (provider llm.Backend, name string) {
	t.Helper()
	cfg := Config()
	ctx, cancel := context.WithTimeout(context.Background(), readyWithin)
	defer cancel()
	provider, err := llm.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("this suite needs the configured model:\n  %v\n\n"+
			"Set ZOAL_ATC_LLM_PROVIDER, ZOAL_ATC_LLM_URL and ZOAL_ATC_LLM_MODEL, or start the provider.", err)
	}
	name = cfg.Provider
	if cfg.Model != "" {
		name += " " + cfg.Model
	}
	if cfg.Provider == llm.ProviderOllama {
		name += " at " + cfg.URL
	}
	return &bounded{provider, perCall}, name
}

// bounded ends a call that outlasts what its suite allows one.
type bounded struct {
	llm.Backend
	perCall time.Duration
}

func (b *bounded) Generate(ctx context.Context, task contract.ModelTask, prompt string) (llm.ProviderResult, error) {
	ctx, cancel := context.WithTimeout(ctx, b.perCall)
	defer cancel()
	return b.Backend.Generate(ctx, task, prompt)
}

func (b *bounded) Chat(ctx context.Context, task contract.ModelTask, conversation contract.ModelConversation) (llm.ProviderResult, error) {
	ctx, cancel := context.WithTimeout(ctx, b.perCall)
	defer cancel()
	return b.Backend.Chat(ctx, task, conversation)
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
