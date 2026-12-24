package event

import (
	"context"
	"log/slog"
	"time"
)

// ConsumerPruner forgets the consumers of every group that hold nothing and
// have stopped reading.
type ConsumerPruner interface {
	PruneConsumers(ctx context.Context, idle time.Duration) (int, error)
}

// PruneConfig is how often consumers are pruned and how long one must have
// stopped reading first.
type PruneConfig struct {
	Every time.Duration
	Idle  time.Duration
}

// Prune forgets dead consumers until the context ends.
//
// A consumer is a console's name in one group, and a console that is scaled
// down or restarted never comes back under the same name. What it held is
// reclaimed by the consoles still running; its name stayed in every group it
// had read. Every console runs this: pruning is idempotent, and a consumer
// with nothing pending is all that is ever removed, so two consoles pruning
// at once lose nothing.
func Prune(ctx context.Context, port ConsumerPruner, cfg PruneConfig, log *slog.Logger) error {
	if cfg.Every <= 0 {
		cfg.Every = 10 * time.Minute
	}
	if cfg.Idle <= 0 {
		cfg.Idle = time.Hour
	}
	if log == nil {
		log = slog.Default()
	}
	ticker := time.NewTicker(cfg.Every)
	defer ticker.Stop()
	for {
		pruned, err := port.PruneConsumers(ctx, cfg.Idle)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if pruned > 0 {
			log.Info("dead consumers pruned", "count", pruned, "idle_over", cfg.Idle)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
