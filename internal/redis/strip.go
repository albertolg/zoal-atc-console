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

// stripLife is how long a clearance is kept without being reissued.
//
// It only bounds a record nobody cleaned up, such as that of a flight that
// disconnected before takeoff. It must be longer than any flight, because every
// position after Delivery works from the strip. It matches the controller
// state's lifetime, so the clearance lasts as long as the controller that
// issued it remembers doing so.
const stripLife = controllerStateTTL

// StripStore is the Redis implementation of the public departure record.
//
// There is one key per flight because a flight has one clearance: an amendment
// overwrites it.
type StripStore struct {
	redis *Client
}

func NewStripStore(client *Client) *StripStore { return &StripStore{redis: client} }

func (s *StripStore) key(flightID string) string {
	return s.redis.Key("clearance-strip", strings.TrimSpace(flightID))
}

// recorded is the strip as it is stored. The issue time is duplicated as an
// integer because the fence is compared in Lua, where RFC 3339 strings would be
// compared as text.
type recorded struct {
	contract.Strip
	IssuedUnixNano int64 `json:"issued_unix_nano"`
}

// Post records a clearance unless one issued later already stands, and reports
// whether it was recorded.
//
// Two consoles can work one flight through a handover, and the overtaken one
// may still finish a turn. The fence on the issue time keeps its older
// clearance from replacing an amendment.
func (s *StripStore) Post(ctx context.Context, strip contract.Strip) (bool, error) {
	if err := strip.Validate(); err != nil {
		return false, err
	}
	issued := strip.IssuedAt.UTC().UnixNano()
	body, err := json.Marshal(recorded{Strip: strip, IssuedUnixNano: issued})
	if err != nil {
		return false, fmt.Errorf("redis strip: encode strip for %s: %w", strip.FlightID, err)
	}
	posted, err := writeIfNotOlder.Run(ctx, s.redis.Raw(), []string{s.key(strip.FlightID)},
		string(body), issued, stripLife.Milliseconds(), "issued_unix_nano").Int64()
	if err != nil {
		return false, fmt.Errorf("redis strip: post %s: %w", strip.FlightID, err)
	}
	return posted == 1, nil
}

// Withdraw removes the clearance it names. One arriving after an amendment
// names a clearance that has been replaced, and leaves its successor alone.
func (s *StripStore) Withdraw(ctx context.Context, flightID, clearanceID string) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis strip: withdraw needs a flight")
	}
	if strings.TrimSpace(clearanceID) == "" {
		// A withdrawal that names no clearance could remove one issued after
		// it.
		return errors.New("redis strip: withdraw needs the clearance to withdraw")
	}
	err := dropIfField.Run(ctx, s.redis.Raw(), []string{s.key(flightID)}, "clearance_id", clearanceID).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis strip: withdraw %s: %w", flightID, err)
	}
	return nil
}

func (s *StripStore) Strip(ctx context.Context, flightID string) (contract.Strip, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return contract.Strip{}, false, nil
	}
	body, err := s.redis.Raw().Get(ctx, s.key(flightID)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return contract.Strip{}, false, nil
	}
	if err != nil {
		return contract.Strip{}, false, fmt.Errorf("redis strip: read %s: %w", flightID, err)
	}
	var record recorded
	if err := json.Unmarshal(body, &record); err != nil {
		return contract.Strip{}, false, fmt.Errorf("redis strip: decode %s: %w", flightID, err)
	}
	return record.Strip, true, nil
}
