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

	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// runwayDecisionTTL outlives any observation (three hours) with room to spare, so
// a field keeps its runway through a gap in reports, and a field nobody has
// asked about for half a day starts again from its weather.
const runwayDecisionTTL = 12 * time.Hour

// RunwayDecisionStore keeps each field's decided configuration (runwayinuse.Decisions).
//
// It is fenced on a revision rather than on the observation's time, because
// one decision is not always newer than another by its observation: a decision
// for a runway the field no longer has is replaced by one from an older
// report. Two consoles weighing the same observation from the same decision
// write the same thing, and the second is refused and reads the first.
type RunwayDecisionStore struct {
	redis *Client
}

func NewRunwayDecisionStore(client *Client) *RunwayDecisionStore {
	return &RunwayDecisionStore{redis: client}
}

func (s *RunwayDecisionStore) key(icao string) string {
	return s.redis.Key("field", "flow", strings.ToUpper(strings.TrimSpace(icao)))
}

var recordRunwayDecision = redisgo.NewScript(`
local revision = tonumber(redis.call('HGET', KEYS[1], 'revision') or '0')
if revision ~= tonumber(ARGV[1]) then
  return 0
end
redis.call('HSET', KEYS[1], 'revision', revision + 1, 'decision', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
`)

// Decided is the field's decision and its revision; zero and false when none
// is recorded.
func (s *RunwayDecisionStore) Decided(ctx context.Context, icao string) (runwayinuse.Decision, int64, bool, error) {
	fields, err := s.redis.Raw().HMGet(ctx, s.key(icao), "revision", "decision").Result()
	if errors.Is(err, redisgo.Nil) {
		return runwayinuse.Decision{}, 0, false, nil
	}
	if err != nil {
		return runwayinuse.Decision{}, 0, false, fmt.Errorf("redis runway decision: load %s: %w", icao, err)
	}
	revisionText, _ := fields[0].(string)
	body, _ := fields[1].(string)
	if revisionText == "" || body == "" {
		return runwayinuse.Decision{}, 0, false, nil
	}
	revision, err := strconv.ParseInt(revisionText, 10, 64)
	if err != nil {
		return runwayinuse.Decision{}, 0, false, fmt.Errorf("redis runway decision: corrupt revision for %s: %w", icao, err)
	}
	var decision runwayinuse.Decision
	if err := json.Unmarshal([]byte(body), &decision); err != nil {
		// A record nothing can read is no decision: the next one replaces it.
		return runwayinuse.Decision{}, revision, false, nil
	}
	return decision, revision, true, nil
}

// Decide records next if the decision is still at revision.
func (s *RunwayDecisionStore) Decide(ctx context.Context, icao string, revision int64, next runwayinuse.Decision) (bool, error) {
	body, err := json.Marshal(next)
	if err != nil {
		return false, fmt.Errorf("redis runway decision: encode %s: %w", icao, err)
	}
	applied, err := recordRunwayDecision.Run(ctx, s.redis.Raw(), []string{s.key(icao)},
		revision, body, runwayDecisionTTL.Milliseconds()).Int()
	if err != nil {
		return false, fmt.Errorf("redis runway decision: decide %s: %w", icao, err)
	}
	return applied == 1, nil
}
