package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

const (
	// generationTTL outlives a connection by a wide margin. The counter only has
	// to stay ahead of itself for as long as an aircraft might still be
	// acknowledging something, and a restart at one would let a stale
	// acknowledgement match a new transmission.
	generationTTL = 24 * time.Hour
)

// GenerationStore allocates delivery-acknowledgement numbers.
//
// They must be unique per aircraft across every console, because the aircraft
// echoes one back and whichever instance is listening has to know which
// transmission it means. A per-process counter would collide the moment a second
// console spoke to the same pilot.
type GenerationStore struct{ redis *Client }

func NewGenerationStore(client *Client) *GenerationStore { return &GenerationStore{redis: client} }

func (s *GenerationStore) key(flightID string) string {
	return s.redis.Key("transmission-generation", flightID)
}

func (s *GenerationStore) Next(ctx context.Context, flightID string) (uint64, error) {
	if strings.TrimSpace(flightID) == "" {
		return 0, errors.New("redis transmission: flight is required")
	}
	pipe := s.redis.Raw().Pipeline()
	next := pipe.Incr(ctx, s.key(flightID))
	pipe.PExpire(ctx, s.key(flightID), generationTTL)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return 0, fmt.Errorf("redis transmission: next generation for %s: %w", flightID, err)
	}
	value, err := next.Result()
	if err != nil {
		return 0, fmt.Errorf("redis transmission: next generation for %s: %w", flightID, err)
	}
	if value <= 0 {
		// The client suppresses its acknowledgement entirely for generation
		// zero, so a zero here would silently turn off delivery reporting.
		return 0, fmt.Errorf("redis transmission: generation counter for %s returned %d", flightID, value)
	}
	return uint64(value), nil
}
