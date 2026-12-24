package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

const controllerStateTTL = 24 * time.Hour

// positionIdleTTL is how long a position keeps a flight it has not decided
// anything about (docs/architecture/positions.md). Two hours, matching the
// interest record; refreshed by every commit.
const positionIdleTTL = 2 * time.Hour

// ARGV[7] is the pilot's turn the input was, which only ever moves the stored
// worked-through mark forward.
//
// ARGV[6] is the unchanged flag: a turn that decided nothing is recorded in the
// inbox and the outbox but leaves state and its version exactly where they are.
// The state key is still touched by EXPIRE, so a flight whose controller only
// ever declines does not let its state age out from under the record of it.
var commitScript = redisgo.NewScript(`
if redis.call('SISMEMBER', KEYS[2], ARGV[2]) == 1 then
	return {2, redis.call('HGET', KEYS[3], ARGV[2]) or ''}
end
local actual = tonumber(redis.call('HGET', KEYS[1], 'version') or '0')
local expected = tonumber(ARGV[1])
if actual ~= expected then
	return {3, ''}
end
if ARGV[6] ~= '1' then
	redis.call('HSET', KEYS[1], 'version', expected + 1, 'body', ARGV[3])
end
local worked = tonumber(ARGV[7] or '0')
if worked > tonumber(redis.call('HGET', KEYS[1], 'worked') or '0') then
	redis.call('HSET', KEYS[1], 'worked', worked)
end
redis.call('SADD', KEYS[2], ARGV[2])
	redis.call('HSET', KEYS[3], ARGV[2], ARGV[5])
redis.call('EXPIRE', KEYS[1], ARGV[4])
redis.call('EXPIRE', KEYS[2], ARGV[4])
	redis.call('EXPIRE', KEYS[3], ARGV[4])
	return {1, ARGV[5]}
`)

// ControllerStateStore makes private controller state available to every
// runtime instance. The Lua commit combines deduplication and compare-and-set.
//
// It lives here rather than in the runtime for the same reason every other
// adapter does: the runtime owns the port, infrastructure implements it, and a
// controller runtime that imported Redis would make routing unable to import
// the runtime without dragging Redis in with it.
type ControllerStateStore struct{ redis *Client }

func NewControllerStateStore(client *Client) *ControllerStateStore {
	return &ControllerStateStore{redis: client}
}

func (s *ControllerStateStore) aggregateTag(ref atcruntime.StateRef) string {
	// Both keys participate in one Lua transaction. The hash tag keeps them in
	// one Redis Cluster slot as well as one standalone Redis transaction.
	if ref.Station != "" {
		return "{" + string(ref.Role) + ":" + ref.Station + ":" + ref.FlightID + "}"
	}
	return "{" + string(ref.Role) + ":" + ref.FlightID + "}"
}

// positionsKey indexes the positions holding a record of one flight.
func (s *ControllerStateStore) positionsKey(flightID string) string {
	return s.redis.Key("controller-positions", "{"+flightID+"}")
}

// Positions is every position of a role holding a record of a flight.
func (s *ControllerStateStore) Positions(ctx context.Context, flightID string, role contract.Role) ([]string, error) {
	members, err := s.redis.Raw().SMembers(ctx, s.positionsKey(flightID)).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis controller state: positions for %s: %w", flightID, err)
	}
	var positions []string
	for _, member := range members {
		if held, station, found := strings.Cut(member, "\x1f"); found && held == string(role) && station != "" {
			positions = append(positions, station)
		}
	}
	sort.Strings(positions)
	return positions, nil
}

func (s *ControllerStateStore) stateKey(ref atcruntime.StateRef) string {
	return s.redis.Key("controller", s.aggregateTag(ref), "state")
}

func (s *ControllerStateStore) inboxKey(ref atcruntime.StateRef) string {
	return s.redis.Key("controller", s.aggregateTag(ref), "inbox")
}

func (s *ControllerStateStore) outboxKey(ref atcruntime.StateRef) string {
	return s.redis.Key("controller", s.aggregateTag(ref), "outbox")
}

func (s *ControllerStateStore) Load(ctx context.Context, ref atcruntime.StateRef) (atcruntime.Snapshot, error) {
	values, err := s.redis.Raw().HMGet(ctx, s.stateKey(ref), "version", "body", "worked").Result()
	if err != nil {
		return atcruntime.Snapshot{}, fmt.Errorf("redis controller state: load %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	if len(values) != 3 || values[0] == nil {
		return atcruntime.Snapshot{}, nil
	}
	var worked uint64
	if values[2] != nil {
		worked, _ = strconv.ParseUint(fmt.Sprint(values[2]), 10, 64)
	}
	version, err := strconv.ParseUint(fmt.Sprint(values[0]), 10, 64)
	if err != nil {
		return atcruntime.Snapshot{}, fmt.Errorf("redis controller state: corrupt state version for %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	body := json.RawMessage(fmt.Sprint(values[1]))
	if !json.Valid(body) {
		return atcruntime.Snapshot{}, fmt.Errorf("redis controller state: corrupt state body for %s/%s", ref.FlightID, ref.Role)
	}
	return atcruntime.Snapshot{Version: version, Body: body, WorkedThrough: worked}, nil
}

func (s *ControllerStateStore) LoadTurn(ctx context.Context, ref atcruntime.StateRef, eventID string) (atcruntime.CommittedTurn, bool, error) {
	body, err := s.redis.Raw().HGet(ctx, s.outboxKey(ref), eventID).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return atcruntime.CommittedTurn{}, false, nil
	}
	if err != nil {
		return atcruntime.CommittedTurn{}, false, fmt.Errorf("redis controller state: load committed turn %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	var turn atcruntime.CommittedTurn
	if err := json.Unmarshal(body, &turn); err != nil {
		return atcruntime.CommittedTurn{}, false, fmt.Errorf("redis controller state: decode committed turn %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	return turn, true, nil
}

func (s *ControllerStateStore) Commit(ctx context.Context, request atcruntime.CommitRequest) (atcruntime.CommitResult, error) {
	ref := request.Ref
	encodedTurn, err := json.Marshal(request.Turn)
	if err != nil {
		return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: encode committed turn %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	unchanged := "0"
	if request.Unchanged {
		unchanged = "1"
	}
	ttl := controllerStateTTL
	if ref.Station != "" {
		ttl = positionIdleTTL
	}
	result, err := commitScript.Run(ctx, s.redis.Raw(),
		[]string{s.stateKey(ref), s.inboxKey(ref), s.outboxKey(ref)},
		request.Expected, request.EventID, string(request.Body),
		int64(ttl/time.Second), string(encodedTurn), unchanged,
		request.WorkedThrough,
	).Result()
	if err != nil {
		return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: commit %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	values, ok := result.([]any)
	if !ok || len(values) != 2 {
		return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: commit returned malformed result %T", result)
	}
	statusValue, err := strconv.ParseUint(fmt.Sprint(values[0]), 10, 8)
	if err != nil {
		return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: commit returned invalid status: %w", err)
	}
	status := atcruntime.CommitStatus(statusValue)
	if status == atcruntime.CommitConflict {
		return atcruntime.CommitResult{Status: status}, nil
	}
	if status != atcruntime.CommitApplied && status != atcruntime.CommitDuplicate {
		return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: commit returned unknown status %d", status)
	}
	var committed atcruntime.CommittedTurn
	if err := json.Unmarshal([]byte(fmt.Sprint(values[1])), &committed); err != nil {
		return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: decode committed turn %s/%s: %w", ref.FlightID, ref.Role, err)
	}
	if ref.Station != "" {
		// Indexed after the commit and outside it: the index is another
		// slot, and a position missing from it costs only that a "new
		// flight" does not reach it — its record still idles out.
		pipe := s.redis.Raw().Pipeline()
		pipe.SAdd(ctx, s.positionsKey(ref.FlightID), string(ref.Role)+"\x1f"+ref.Station)
		pipe.Expire(ctx, s.positionsKey(ref.FlightID), positionIdleTTL)
		if _, err := pipe.Exec(ctx); err != nil {
			return atcruntime.CommitResult{}, fmt.Errorf("redis controller state: index %s at %s: %w", ref.FlightID, ref.Station, err)
		}
	}
	return atcruntime.CommitResult{Status: status, Turn: committed}, nil
}
