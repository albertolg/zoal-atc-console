package redis

import (
	"context"
	"errors"
	"fmt"

	redisgo "github.com/redis/go-redis/v9"
)

// FleetConsoleStore is what each console that flies a share of the AI fleet says of
// itself to the others: what it holds, and how much it can take.
//
// It is one hash, because every console reads all of it each time it writes its own.
// An entry carries the time it was written in its body: whoever reads it decides how
// old is too old, and removes one of a console long gone.
type FleetConsoleStore struct {
	redis *Client
}

// NewFleetConsoleStore is that hash.
func NewFleetConsoleStore(client *Client) *FleetConsoleStore {
	return &FleetConsoleStore{redis: client}
}

func (s *FleetConsoleStore) key() string { return s.redis.Key("fleet-consoles") }

// Exchange writes what this console says of itself and reads what every console
// does, this one included, in one round trip.
func (s *FleetConsoleStore) Exchange(ctx context.Context, console string, body []byte) (map[string][]byte, error) {
	pipe := s.redis.Raw().Pipeline()
	pipe.HSet(ctx, s.key(), console, body)
	all := pipe.HGetAll(ctx, s.key())
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis fleet consoles: exchange: %w", err)
	}
	out := make(map[string][]byte, len(all.Val()))
	for name, body := range all.Val() {
		out[name] = []byte(body)
	}
	return out, nil
}

// Remove takes consoles that have gone off the list.
func (s *FleetConsoleStore) Remove(ctx context.Context, consoles ...string) error {
	if len(consoles) == 0 {
		return nil
	}
	if err := s.redis.Raw().HDel(ctx, s.key(), consoles...).Err(); err != nil {
		return fmt.Errorf("redis fleet consoles: remove: %w", err)
	}
	return nil
}
