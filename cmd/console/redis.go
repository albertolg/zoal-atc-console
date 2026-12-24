package main

import (
	"context"
	"fmt"
	"log/slog"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// openRedis reaches the shared state every console works from.
// Reaching it is not optional. An instance that cannot see it could not tell
// whether another console already owns the aircraft about to connect, and two
// consoles answering one pilot is worse than one console failing to start.
func openRedis(ctx context.Context, cfg config, log *slog.Logger) (*redisstore.Client, error) {
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: cfg.RedisAddr, Prefix: cfg.RedisPrefix})
	if err != nil {
		return nil, fmt.Errorf("console cannot reach Redis at %q: %w", cfg.RedisAddr, err)
	}
	if client.InMemory() {
		// Everything works and nothing is kept. Said once, loudly, because a
		// console that loses every queued turn, clearance and lease on restart
		// looks exactly like a healthy one until it restarts.
		log.Warn("no Redis address: running Redis inside this process, so there is no persistent message queue",
			"addr", client.Addr(),
			"detail", "queued work, controller state and leases are lost on restart, and no other console can share this one; set -redis or ZOAL_ATC_REDIS to keep them")
	}
	return client, nil
}
