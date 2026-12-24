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

// stripLife is how long a clearance stays on the board without being reissued.
//
// A strip is not a lease and nothing is waiting to take it, so this is only the
// outer bound on a record nobody cleaned up: a flight that disconnected between
// its clearance and its takeoff leaves one behind, and a console that never
// comes back leaves it forever. A flight still in the air must never outlive
// its strip, though, because every position after Delivery works from it: six
// hours here took a CYYZ-KLAX flight's arrival away from Los Angeles Center
// before it was due to descend. The bound is the controller state's, so the
// clearance on the board lasts as long as the controller that issued it remembers
// issuing it, and that covers the longest scheduled flights flown today.
const stripLife = controllerStateTTL

// StripStore is the Redis implementation of the public departure record.
//
// One key per flight, because one flight has one clearance: an amendment
// overwrites rather than appends, and "what is this aircraft cleared to do?"
// has one answer on every console at once.
type StripStore struct {
	redis *Client
}

func NewStripStore(client *Client) *StripStore { return &StripStore{redis: client} }

func (s *StripStore) key(flightID string) string {
	return s.redis.Key("clearance-strip", strings.TrimSpace(flightID))
}

// recorded is the strip as it is written down. The issue time is duplicated as
// an integer because the fence is compared inside Redis, and comparing RFC 3339
// strings in Lua would be comparing text.
type recorded struct {
	contract.Strip
	IssuedUnixNano int64 `json:"issued_unix_nano"`
}

// Post is fenced on the moment the clearance was issued.
//
// Two consoles can be working one flight through a handover, and the one that
// has been overtaken may still finish a turn. Its clearance is real but it is
// old, and applying it would put a cancelled or superseded clearance back on
// the board. So a strip only replaces one issued no later than itself, and the
// caller is told which one stands.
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

// Withdraw is the same fence in reverse. A withdrawal names the clearance
// it is withdrawing, so one arriving after an amendment refers to a clearance
// that no longer stands and leaves its successor alone.
func (s *StripStore) Withdraw(ctx context.Context, flightID, clearanceID string) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis strip: withdraw needs a flight")
	}
	if strings.TrimSpace(clearanceID) == "" {
		// A withdrawal that names no clearance would remove whatever happened
		// to be there, including a clearance issued after it.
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
