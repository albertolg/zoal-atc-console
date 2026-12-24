package llm

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Loader loads a model without asking it anything.
type Loader interface {
	Load(ctx context.Context) error
}

// Pilots says whether a person is flying.
type Pilots interface {
	Flying(ctx context.Context) (bool, error)
}

// PilotsFunc adapts a function, for the composition root and tests.
type PilotsFunc func(ctx context.Context) (bool, error)

func (f PilotsFunc) Flying(ctx context.Context) (bool, error) { return f(ctx) }

type WarmerConfig struct {
	// Every is how often a loaded model is told to stay, inside the half hour
	// the provider keeps one it has not been asked anything.
	Every time.Duration
	// Check is how often the sky is looked at, and so how soon the model is
	// loading after a pilot connects.
	Check time.Duration
	// Timeout bounds one load.
	Timeout time.Duration
	Now     func() time.Time
}

// Warmer keeps the controllers' model loaded while a pilot is flying.
//
// A pilot calling by button uses no model, so a flight can go an hour without
// asking it anything and the provider unloads it. Over Pueblo the next call was
// a mayday, and ten of the twenty seconds before its answer were the model
// loading (#1388). With nobody flying it is left to unload, because the memory
// is the host's.
type Warmer struct {
	model   Loader
	pilots  Pilots
	every   time.Duration
	check   time.Duration
	timeout time.Duration
	now     func() time.Time
	log     *slog.Logger
	loaded  time.Time
}

// NewWarmer keeps model loaded while pilots are flying.
func NewWarmer(model Loader, pilots Pilots, cfg WarmerConfig, log *slog.Logger) (*Warmer, error) {
	if model == nil || pilots == nil {
		return nil, fmt.Errorf("llm: a model to keep loaded and the pilots flying are required")
	}
	if cfg.Every <= 0 {
		cfg.Every = 10 * time.Minute
	}
	if cfg.Check <= 0 {
		cfg.Check = 15 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Warmer{model: model, pilots: pilots, every: cfg.Every, check: cfg.Check,
		timeout: cfg.Timeout, now: cfg.Now, log: log}, nil
}

// Run keeps the model loaded until the context ends.
func (w *Warmer) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.check)
	defer ticker.Stop()
	for {
		w.keep(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// keep loads the model where a pilot is flying and it is due. A failure is
// tried again at the next check: the calls themselves have their own answer to
// a provider that is not there.
func (w *Warmer) keep(ctx context.Context) {
	flying, err := w.pilots.Flying(ctx)
	if err != nil {
		w.log.Warn("cannot tell whether a pilot is flying, model left as it is", "error", err)
		return
	}
	if !flying {
		// The next pilot's model is loaded as they connect.
		w.loaded = time.Time{}
		return
	}
	if !w.loaded.IsZero() && w.now().Sub(w.loaded) < w.every {
		return
	}
	loading, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	started := w.now()
	if err := w.model.Load(loading); err != nil {
		w.log.Warn("controller model could not be kept loaded", "error", err)
		return
	}
	w.loaded = w.now()
	w.log.Debug("controller model kept loaded", "took", w.loaded.Sub(started))
}
