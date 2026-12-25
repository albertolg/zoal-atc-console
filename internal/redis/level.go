package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// LevelStore is the Redis implementation of level authority.
type LevelStore struct {
	redis *Client
}

func NewLevelStore(client *Client) *LevelStore { return &LevelStore{redis: client} }

func (s *LevelStore) key(flightID string) string {
	return s.redis.Key("level", strings.TrimSpace(flightID))
}

// storedLevel carries the assignment time as milliseconds alongside the record,
// because the fence compares it inside Redis.
type storedLevel struct {
	contract.LevelAssignment
	AtMillis int64 `json:"at_ms"`
}

func (s *LevelStore) Assign(ctx context.Context, assignment contract.LevelAssignment) error {
	if err := assignment.Validate(); err != nil {
		return err
	}
	ttl := assignment.Until.Sub(assignment.At)
	body, err := json.Marshal(storedLevel{LevelAssignment: assignment, AtMillis: assignment.At.UnixMilli()})
	if err != nil {
		return fmt.Errorf("redis level: encode assignment: %w", err)
	}
	// The older of two assignments is dropped: two consoles working one flight
	// can both write, and the later one is what the aircraft was told last.
	if err := writeIfNotOlder.Run(ctx, s.redis.Raw(), []string{s.key(assignment.FlightID)},
		string(body), assignment.At.UnixMilli(), ttl.Milliseconds(), "at_ms").Err(); err != nil {
		return fmt.Errorf("redis level: assign %s: %w", assignment.FlightID, err)
	}
	return nil
}

func (s *LevelStore) Assigned(ctx context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.key(flightID)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return contract.LevelAssignment{}, false, nil
	}
	if err != nil {
		return contract.LevelAssignment{}, false, fmt.Errorf("redis level: read %s: %w", flightID, err)
	}
	var stored storedLevel
	if err := json.Unmarshal(body, &stored); err != nil {
		return contract.LevelAssignment{}, false, fmt.Errorf("redis level: decode %s: %w", flightID, err)
	}
	return stored.LevelAssignment, true, nil
}

var _ contract.Levels = (*LevelStore)(nil)
