package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// landingOrderTTL outlives every line in an order. A field nobody lands at is
// forgotten.
const landingOrderTTL = time.Hour

// LandingOrderStore is the Redis implementation of contract.LandingOrder: one record a
// field, fenced on its revision.
type LandingOrderStore struct {
	redis *Client
}

func NewLandingOrderStore(client *Client) *LandingOrderStore {
	return &LandingOrderStore{redis: client}
}

func (s *LandingOrderStore) key(facility string) string {
	return s.redis.Key("field", "landing", strings.ToUpper(strings.TrimSpace(facility)))
}

var recordLandingOrder = redisgo.NewScript(`
local revision = tonumber(redis.call('HGET', KEYS[1], 'revision') or '0')
if revision ~= tonumber(ARGV[1]) then
  return 0
end
redis.call('HSET', KEYS[1], 'revision', revision + 1, 'places', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
`)

func (s *LandingOrderStore) Landing(ctx context.Context, facility string) ([]contract.LandingPlace, int64, error) {
	fields, err := s.redis.Raw().HMGet(ctx, s.key(facility), "revision", "places").Result()
	if err != nil {
		return nil, 0, fmt.Errorf("redis landing order: load %s: %w", facility, err)
	}
	revisionText, _ := fields[0].(string)
	body, _ := fields[1].(string)
	if revisionText == "" {
		return nil, 0, nil
	}
	revision, err := strconv.ParseInt(revisionText, 10, 64)
	if err != nil {
		return nil, 0, fmt.Errorf("redis landing order: corrupt revision for %s: %w", facility, err)
	}
	var places []contract.LandingPlace
	if err := json.Unmarshal([]byte(body), &places); err != nil {
		// Unreadable is no order: the next record replaces it.
		return nil, revision, nil
	}
	return places, revision, nil
}

func (s *LandingOrderStore) RecordLanding(ctx context.Context, facility string, revision int64, places []contract.LandingPlace) (bool, error) {
	for i := range places {
		if err := places[i].Validate(); err != nil {
			return false, err
		}
	}
	body, err := json.Marshal(places)
	if err != nil {
		return false, fmt.Errorf("redis landing order: encode %s: %w", facility, err)
	}
	applied, err := recordLandingOrder.Run(ctx, s.redis.Raw(), []string{s.key(facility)},
		revision, body, landingOrderTTL.Milliseconds()).Int()
	if err != nil {
		return false, fmt.Errorf("redis landing order: record %s: %w", facility, err)
	}
	return applied == 1, nil
}
