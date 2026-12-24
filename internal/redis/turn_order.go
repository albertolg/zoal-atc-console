package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

const turnOrderTTL = 24 * time.Hour

var assignTurnOrdinal = redisgo.NewScript(`
local existing = redis.call('HGET', KEYS[1], ARGV[1])
if existing then
  return existing
end
local ordinal = redis.call('HINCRBY', KEYS[1], 'last', 1)
redis.call('HSET', KEYS[1], ARGV[1], ordinal)
redis.call('EXPIRE', KEYS[1], ARGV[2])
return ordinal
`)

// TurnOrderStore numbers a flight's turns in the order they were first seen,
// and gives a turn seen again the number it already has.
type TurnOrderStore struct{ redis *Client }

func NewTurnOrderStore(client *Client) *TurnOrderStore {
	return &TurnOrderStore{redis: client}
}

func (s *TurnOrderStore) Assign(ctx context.Context, flightID, turnID string) (uint64, error) {
	if strings.TrimSpace(flightID) == "" || strings.TrimSpace(turnID) == "" {
		return 0, fmt.Errorf("redis turn order: flight and turn are required")
	}
	flightSum := sha256.Sum256([]byte(flightID))
	turnSum := sha256.Sum256([]byte(turnID))
	tag := "{" + hex.EncodeToString(flightSum[:]) + "}"
	key := s.redis.Key("audio-order", tag)
	ordinal, err := assignTurnOrdinal.Run(
		ctx, s.redis.Raw(), []string{key}, hex.EncodeToString(turnSum[:]), int64(turnOrderTTL/time.Second),
	).Uint64()
	if err != nil {
		return 0, fmt.Errorf("redis turn order: assign %s: %w", turnID, err)
	}
	return ordinal, nil
}
