package main

import (
	"context"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// languageModel requires and warms the configured model, and wraps it in the
// service that bounds, records and recovers every call a controller
// makes.
//
// A console started with no model (-llm-url=none) is the same console with
// every model call answering "absent": calls made by button are understood by
// the role that offered them, and a spoken or typed one gets the answer a
// failed provider gets (docs/architecture/pilot-menu.md). A model that is
// configured and not ready is still fatal, because somebody asked for it.
func (c *console) languageModel(ctx context.Context) (contract.LanguageModel, error) {
	if !c.cfg.HasModel() {
		c.log.Warn("no controller language model: calls are taken by button, and spoken or typed calls are answered as a provider that is not there")
		return &contract.AbsentModel{}, nil
	}
	readyCtx, cancel := context.WithTimeout(ctx, c.cfg.JudgeTimeout())
	provider, err := llm.Open(readyCtx, c.cfg.Backend())
	cancel()
	if err != nil {
		err = fmt.Errorf("controller model is not ready: %w", err)
		if c.cfg.LLMProvider == llm.ProviderOllama {
			err = fmt.Errorf("%w\n\nStart Ollama and install the model with:  ollama pull %s", err, c.cfg.LLMModel)
		}
		return nil, err
	}
	language, err := llm.NewService(provider, redisstore.NewModelCompletionStore(c.redis, 0), c.streams,
		llm.ServiceConfig{Timeout: c.cfg.JudgeTimeout(), QuickTimeout: c.cfg.LLMQuick, Concurrent: c.cfg.LLMConcurrent}, c.log)
	if err != nil {
		return nil, err
	}
	c.log.Info("controller language model ready",
		"provider", provider.Name(), "model", c.cfg.LLMModel, "concurrency", c.cfg.LLMConcurrent)
	return language, nil
}

// startModelWarmer keeps the controllers' model loaded while a pilot is flying.
// The console's own aircraft do not count: they call by button. Only Ollama has
// a model to load: a CLI's is its service's.
func (c *console) startModelWarmer(ctx context.Context, flights *flight.Flights) error {
	if !c.cfg.HasModel() || c.cfg.LLMProvider != llm.ProviderOllama {
		return nil
	}
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: c.cfg.LLMURL, Model: c.cfg.LLMModel})
	if err != nil {
		return err
	}
	warmer, err := llm.NewWarmer(provider, llm.PilotsFunc(func(ctx context.Context) (bool, error) {
		records, err := flights.List(ctx)
		for _, record := range records {
			if record.Connected && !flight.Simulated(record.ID) {
				return true, nil
			}
		}
		return false, err
	}), llm.WarmerConfig{}, c.log)
	if err != nil {
		return err
	}
	go c.workers.run(ctx, "model warmer", warmer.Run)
	return nil
}
