package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// AircraftQueryStore remembers what the aircraft was asked, until it answers.
// Two minutes is far past the open tier's wait for a reading.
type AircraftQueryStore struct{ redis *Client }

func NewAircraftQueryStore(client *Client) *AircraftQueryStore {
	return &AircraftQueryStore{redis: client}
}

func (s *AircraftQueryStore) key(flightID string, queryID uint64) string {
	return s.redis.Key("aircraft-query", flightID, strconv.FormatUint(queryID, 10))
}

func (s *AircraftQueryStore) Asked(ctx context.Context, record transmission.QueryRecord) error {
	body, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("redis transmission: encode query: %w", err)
	}
	if err := s.redis.Raw().Set(ctx, s.key(record.FlightID, record.QueryID), body, 2*time.Minute).Err(); err != nil {
		return fmt.Errorf("redis transmission: record query %s/%d: %w", record.FlightID, record.QueryID, err)
	}
	return nil
}

func (s *AircraftQueryStore) Answered(ctx context.Context, flightID string, queryID uint64) (transmission.QueryRecord, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.key(flightID, queryID)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return transmission.QueryRecord{}, false, nil
	}
	if err != nil {
		return transmission.QueryRecord{}, false, fmt.Errorf("redis transmission: load query %s/%d: %w", flightID, queryID, err)
	}
	var record transmission.QueryRecord
	if err := json.Unmarshal(body, &record); err != nil {
		return transmission.QueryRecord{}, false, fmt.Errorf("redis transmission: decode query: %w", err)
	}
	return record, true, nil
}
