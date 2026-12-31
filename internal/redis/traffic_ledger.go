package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/traffic"
)

// TrafficLedgerStore is traffic.Ledger over Redis: what each cockpit has been
// sent, shared by every console publishing traffic, so a pilot whose reports
// land on several consoles in turn gets each sample once.
//
// One hash per cockpit: "at" the moment its last frame was claimed, "seq" the
// frame sequence, and "t:<target>" the version of each target it holds. The
// relay claim is a key of its own per reporting pilot.
type TrafficLedgerStore struct {
	redis *Client
}

// trafficLedgerTTL is how long a cockpit's record outlives its last frame,
// which is long enough for the client to reconnect.
const trafficLedgerTTL = 10 * time.Minute

func NewTrafficLedgerStore(client *Client) *TrafficLedgerStore {
	return &TrafficLedgerStore{redis: client}
}

// claimTrafficFrame claims a cockpit's next frame and works out its news.
// ARGV: now ms, interval ms, ttl ms, then id and version pairs, nearest first.
// Returns {seq, {ids to send}, {ids removed}}, or false when not due.
var claimTrafficFrame = redisgo.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local at = tonumber(redis.call('HGET', key, 'at') or '')
if at and now - at < tonumber(ARGV[2]) then return false end
redis.call('HSET', key, 'at', ARGV[1])
local seq = redis.call('HINCRBY', key, 'seq', 1)
local held = {}
local flat = redis.call('HGETALL', key)
for i = 1, #flat, 2 do
  if string.sub(flat[i], 1, 2) == 't:' then held[string.sub(flat[i], 3)] = flat[i + 1] end
end
local send, current = {}, {}
for i = 4, #ARGV, 2 do
  local id, version = ARGV[i], ARGV[i + 1]
  local had = held[id]
  current[id] = true
  if had == nil or (version ~= '0' and had ~= version) then
    table.insert(send, id)
    redis.call('HSET', key, 't:' .. id, version)
  end
end
local removed = {}
for id in pairs(held) do
  if not current[id] then
    table.insert(removed, id)
    redis.call('HDEL', key, 't:' .. id)
  end
end
redis.call('PEXPIRE', key, ARGV[3])
return {seq, send, removed}
`)

// recordTrafficRelay marks a target sent to a cockpit on its own.
// ARGV: target, ttl ms. Returns the sequence.
var recordTrafficRelay = redisgo.NewScript(`
local key = KEYS[1]
redis.call('HSETNX', key, 't:' .. ARGV[1], '0')
local seq = redis.call('HINCRBY', key, 'seq', 1)
redis.call('PEXPIRE', key, ARGV[2])
return seq
`)

// claimTrafficRelay claims the relay of one pilot's report.
// ARGV: observed ms, interval ms, ttl ms. Returns 1 when due.
var claimTrafficRelay = redisgo.NewScript(`
local last = tonumber(redis.call('GET', KEYS[1]) or '')
local observed = tonumber(ARGV[1])
if last and observed - last < tonumber(ARGV[2]) and observed >= last then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3])
return 1
`)

func (l *TrafficLedgerStore) Frame(ctx context.Context, pilot string, now time.Time, interval time.Duration, near []traffic.Version) (traffic.Plan, bool, error) {
	args := make([]any, 0, 3+2*len(near))
	args = append(args, now.UnixMilli(), interval.Milliseconds(), trafficLedgerTTL.Milliseconds())
	for _, v := range near {
		args = append(args, v.ID, strconv.FormatInt(v.At, 10))
	}
	result, err := claimTrafficFrame.Run(ctx, l.redis.Raw(), []string{l.redis.Key("traffic-sent", pilot)}, args...).Result()
	if errors.Is(err, redisgo.Nil) {
		return traffic.Plan{}, false, nil
	}
	if err != nil {
		return traffic.Plan{}, false, fmt.Errorf("redis traffic ledger: frame for %s: %w", pilot, err)
	}
	parts, ok := result.([]any)
	if !ok || len(parts) != 3 {
		return traffic.Plan{}, false, fmt.Errorf("redis traffic ledger: frame for %s: unexpected reply %v", pilot, result)
	}
	seq, _ := parts[0].(int64)
	return traffic.Plan{Seq: uint64(seq), Send: luaStrings(parts[1]), Removed: luaStrings(parts[2])}, true, nil
}

func (l *TrafficLedgerStore) Relayed(ctx context.Context, pilots []string, target string) ([]uint64, error) {
	if len(pilots) == 0 {
		return nil, nil
	}
	keys := func(pilot string) []string { return []string{l.redis.Key("traffic-sent", pilot)} }
	ttl := trafficLedgerTTL.Milliseconds()
	results := make([]*redisgo.Cmd, len(pilots))
	pipe := l.redis.Raw().Pipeline()
	for i, pilot := range pilots {
		results[i] = pipe.EvalSha(ctx, recordTrafficRelay.Hash(), keys(pilot), target, ttl)
	}
	_, _ = pipe.Exec(ctx)

	seqs := make([]uint64, len(pilots))
	recorded := false
	var first error
	for i, pilot := range pilots {
		seq, err := results[i].Int64()
		if redisgo.HasErrorPrefix(err, "NOSCRIPT") {
			// A Redis that has not seen the script: Run sends it.
			seq, err = recordTrafficRelay.Run(ctx, l.redis.Raw(), keys(pilot), target, ttl).Int64()
		}
		if err != nil {
			if first == nil {
				first = fmt.Errorf("redis traffic ledger: relay to %s: %w", pilot, err)
			}
			continue
		}
		seqs[i], recorded = uint64(seq), true
	}
	if !recorded {
		return nil, first
	}
	return seqs, first
}

func (l *TrafficLedgerStore) RelayDue(ctx context.Context, pilot string, observed time.Time, interval time.Duration) (bool, error) {
	due, err := claimTrafficRelay.Run(ctx, l.redis.Raw(), []string{l.redis.Key("traffic-relayed", pilot)},
		observed.UnixMilli(), interval.Milliseconds(), trafficLedgerTTL.Milliseconds()).Int()
	if err != nil {
		return false, fmt.Errorf("redis traffic ledger: relay of %s: %w", pilot, err)
	}
	return due == 1, nil
}

// luaStrings is a Lua array of strings as Go's.
func luaStrings(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

var _ traffic.Ledger = (*TrafficLedgerStore)(nil)
