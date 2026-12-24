package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// recordingTTL outlives any one flight and forgets a pilot who stopped flying.
const recordingTTL = 7 * 24 * time.Hour

// RecordingSessionStore says which recording an event of a flight belongs to.
//
// A recording is one flight session, and a session is bounded by the pilot
// pressing "new flight". Every console that records has to agree where an event
// goes without talking to the others, so the boundaries are kept here: an
// event belongs to the session that began most recently at or before it.
type RecordingSessionStore struct {
	redis *Client
	ttl   time.Duration
}

func NewRecordingSessionStore(client *Client, ttl time.Duration) *RecordingSessionStore {
	if ttl <= 0 {
		ttl = recordingTTL
	}
	return &RecordingSessionStore{redis: client, ttl: ttl}
}

func (s *RecordingSessionStore) boundaries(flightID string) string {
	return s.redis.Key("recording-sessions", flightID)
}

func (s *RecordingSessionStore) first(flightID string) string {
	return s.redis.Key("recording-first", flightID)
}

// Began is when the session holding an event at `at` began: the latest "new
// flight" at or before it, or, before there has been one, the first event any
// console saw for this flight.
func (s *RecordingSessionStore) Began(ctx context.Context, flightID string, at time.Time) (time.Time, error) {
	if strings.TrimSpace(flightID) == "" {
		return time.Time{}, errors.New("redis recording: flight is required")
	}
	raw := s.redis.Raw()
	latest, err := raw.ZRangeArgs(ctx, redisgo.ZRangeArgs{
		Key: s.boundaries(flightID), ByScore: true, Rev: true,
		// Reversed, the range starts at its highest score.
		Start: strconv.FormatInt(at.UnixMilli(), 10), Stop: "-inf", Count: 1,
	}).Result()
	if err != nil {
		return time.Time{}, fmt.Errorf("redis recording: sessions for %s: %w", flightID, err)
	}
	if len(latest) == 1 {
		return recordedMillis(latest[0])
	}
	key := s.first(flightID)
	if err := raw.SetNX(ctx, key, at.UnixMilli(), s.ttl).Err(); err != nil {
		return time.Time{}, fmt.Errorf("redis recording: first event for %s: %w", flightID, err)
	}
	held, err := raw.Get(ctx, key).Result()
	if err != nil {
		return time.Time{}, fmt.Errorf("redis recording: first event for %s: %w", flightID, err)
	}
	return recordedMillis(held)
}

// Ended starts a new session at `at`.
func (s *RecordingSessionStore) Ended(ctx context.Context, flightID string, at time.Time) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis recording: flight is required")
	}
	key := s.boundaries(flightID)
	stamp := at.UnixMilli()
	pipe := s.redis.Raw().TxPipeline()
	pipe.ZAdd(ctx, key, redisgo.Z{Score: float64(stamp), Member: strconv.FormatInt(stamp, 10)})
	pipe.Expire(ctx, key, s.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis recording: end session for %s: %w", flightID, err)
	}
	return nil
}

func recordedMillis(raw string) (time.Time, error) {
	stamp, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("redis recording: bad timestamp %q", raw)
	}
	return time.UnixMilli(stamp).UTC(), nil
}
