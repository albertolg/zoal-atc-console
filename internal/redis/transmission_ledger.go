package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// ledgerTTL bounds a queued transmission waiting to be acknowledged. The client
// defers its acknowledgement until the estimated playback window elapses, so
// this has to outlast a long transmission comfortably.
const ledgerTTL = 10 * time.Minute

// TransmissionLedgerStore remembers what was queued, until the aircraft says what
// became of it.
type TransmissionLedgerStore struct {
	redis *Client
	ttl   time.Duration
}

func NewTransmissionLedgerStore(client *Client, ttl time.Duration) *TransmissionLedgerStore {
	if ttl <= 0 {
		ttl = ledgerTTL
	}
	return &TransmissionLedgerStore{redis: client, ttl: ttl}
}

func (s *TransmissionLedgerStore) key(flightID string, generation uint64) string {
	return s.redis.Key("transmission-sent", flightID, strconv.FormatUint(generation, 10))
}

func (s *TransmissionLedgerStore) Queued(ctx context.Context, record transmission.Record) error {
	if strings.TrimSpace(record.FlightID) == "" || record.Generation == 0 {
		return errors.New("redis transmission: ledger needs a flight and a generation")
	}
	body, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("redis transmission: encode ledger entry: %w", err)
	}
	if err := s.redis.Raw().Set(ctx, s.key(record.FlightID, record.Generation), body, s.ttl).Err(); err != nil {
		return fmt.Errorf("redis transmission: record %s/%d: %w", record.FlightID, record.Generation, err)
	}
	return nil
}

func (s *TransmissionLedgerStore) Sent(ctx context.Context, flightID string, generation uint64) (transmission.Record, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.key(flightID, generation)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return transmission.Record{}, false, nil
	}
	if err != nil {
		return transmission.Record{}, false, fmt.Errorf("redis transmission: load %s/%d: %w", flightID, generation, err)
	}
	var record transmission.Record
	if err := json.Unmarshal(body, &record); err != nil {
		return transmission.Record{}, false, fmt.Errorf("redis transmission: decode %s/%d: %w", flightID, generation, err)
	}
	return record, true, nil
}
