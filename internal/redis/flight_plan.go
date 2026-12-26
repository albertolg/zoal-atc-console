package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
)

// planTTL outlives a flight: a plan filed before pushback is still needed on
// arrival, and a pilot who reconnects has not refiled.
const planTTL = 24 * time.Hour

// FlightPlanStore holds the plan filed for one flight, canonically, so every
// console in a fleet clears the same aircraft to the same place.
type FlightPlanStore struct {
	redis *Client
	ttl   time.Duration
}

func NewFlightPlanStore(client *Client, ttl time.Duration) *FlightPlanStore {
	if ttl <= 0 {
		ttl = planTTL
	}
	return &FlightPlanStore{redis: client, ttl: ttl}
}

func (s *FlightPlanStore) key(flightID string) string {
	return s.redis.Key("flight-plan", flightID)
}

// saveScript keeps the newer plan, so a late write from a slow instance cannot
// put back a plan the pilot has replaced.
//
// Times are compared with their fractions written out in full: RFC 3339 drops
// trailing zeros, and "14:00:00Z" sorts after "14:00:00.5Z".
var saveScript = redisgo.NewScript(`
local function instant(written)
  local fraction = string.match(written, '%.(%d+)') or ''
  return string.sub(written, 1, 19) .. fraction .. string.rep('0', 9 - #fraction)
end
local held = redis.call('GET', KEYS[1])
if held then
  local previous = cjson.decode(held)
  if previous.filed_at and instant(previous.filed_at) > instant(ARGV[2]) then
    return 0
  end
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3])
return 1
`)

func (s *FlightPlanStore) Save(ctx context.Context, plan flightplan.Plan) error {
	if err := plan.Validate(); err != nil {
		return err
	}
	plan.FiledAt = plan.FiledAt.UTC()
	body, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("redis flight plan: encode: %w", err)
	}
	err = saveScript.Run(ctx, s.redis.Raw(), []string{s.key(plan.FlightID)},
		string(body), plan.FiledAt.Format(time.RFC3339Nano), s.ttl.Milliseconds()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight plan: save for %s: %w", plan.FlightID, err)
	}
	return nil
}

func (s *FlightPlanStore) Get(ctx context.Context, flightID string) (flightplan.Plan, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return flightplan.Plan{}, false, errors.New("redis flight plan: flight is required")
	}
	body, err := s.redis.Raw().Get(ctx, s.key(flightID)).Result()
	if errors.Is(err, redisgo.Nil) {
		return flightplan.Plan{}, false, nil
	}
	if err != nil {
		return flightplan.Plan{}, false, fmt.Errorf("redis flight plan: read for %s: %w", flightID, err)
	}
	var plan flightplan.Plan
	if err := json.Unmarshal([]byte(body), &plan); err != nil {
		return flightplan.Plan{}, false, fmt.Errorf("redis flight plan: decode for %s: %w", flightID, err)
	}
	return plan, true, nil
}

// Callsigns is what the plans of many flights call them, in one round trip. A
// flight with no plan, one that names nothing or one that cannot be decoded is
// left out.
func (s *FlightPlanStore) Callsigns(ctx context.Context, flightIDs []string) (map[string]string, error) {
	pipe := s.redis.Raw().Pipeline()
	plans := make([]*redisgo.StringCmd, len(flightIDs))
	for i, id := range flightIDs {
		plans[i] = pipe.Get(ctx, s.key(id))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis flight plan: read %d callsigns: %w", len(flightIDs), err)
	}
	callsigns := make(map[string]string, len(flightIDs))
	for i, id := range flightIDs {
		body, err := plans[i].Result()
		if err != nil {
			continue
		}
		var plan flightplan.Plan
		if json.Unmarshal([]byte(body), &plan) == nil && plan.Callsign != "" {
			callsigns[id] = plan.Callsign
		}
	}
	return callsigns, nil
}
