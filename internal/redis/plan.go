package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// planLinger is how long a flight's plans outlive the last one written.
const planLinger = 30 * time.Minute

// PlanStore keeps the newest plan each position has for each flight: one hash
// per flight, one field per position. Nothing decides anything from it.
type PlanStore struct {
	redis *Client
}

func NewPlanStore(client *Client) *PlanStore { return &PlanStore{redis: client} }

func (s *PlanStore) key(flightID string) string { return s.redis.Key("controller-plan", flightID) }

func planField(record atcruntime.PlanRecord) string {
	return string(record.Role) + "|" + record.StationID
}

// Keep replaces a position's plan, and an empty one removes it.
func (s *PlanStore) Keep(ctx context.Context, record atcruntime.PlanRecord) error {
	if strings.TrimSpace(record.FlightID) == "" {
		return errors.New("redis plan: a plan needs a flight")
	}
	key := s.key(record.FlightID)
	if record.Plan.IsZero() {
		if err := s.redis.Raw().HDel(ctx, key, planField(record)).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
			return fmt.Errorf("redis plan: clear %s: %w", record.FlightID, err)
		}
		return nil
	}
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	pipe := s.redis.Raw().Pipeline()
	pipe.HSet(ctx, key, planField(record), body)
	pipe.PExpire(ctx, key, planLinger)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis plan: keep %s: %w", record.FlightID, err)
	}
	return nil
}

// Plans is every position's newest plan for a flight, newest first.
func (s *PlanStore) Plans(ctx context.Context, flightID string) ([]atcruntime.PlanRecord, error) {
	fields, err := s.redis.Raw().HGetAll(ctx, s.key(flightID)).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis plan: read %s: %w", flightID, err)
	}
	out := make([]atcruntime.PlanRecord, 0, len(fields))
	for _, body := range fields {
		var record atcruntime.PlanRecord
		if json.Unmarshal([]byte(body), &record) == nil {
			out = append(out, record)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

var _ atcruntime.PlanSink = (*PlanStore)(nil)
