package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// sequencerLinger bounds how long an unreleased turn survives. A flight that
// stopped talking mid-gap should not keep a key forever.
const sequencerLinger = 6 * time.Hour

// sequenceTurns is every change to one flight's run of turns, and the hand-out
// that follows it. ARGV: mode (offer, abandon, assigned, sweep), ordinal,
// payload, waitUntil, now, redeliver, linger, all times in milliseconds.
//
// A turn is handed out and then kept until whoever was handed it says it has
// been assigned: released is the last turn handed out, confirmed the last one
// assigned. Deleting a turn at the moment it was handed out lost it whenever
// the console carrying it failed before publishing it — a crash, or one
// refused write to Redis — because the transcript redelivered after that
// found its ordinal already released and nothing left to release.
//
// While a console is carrying a run nobody is handed the next one, so a
// flight's turns reach a controller's stream in the order they were spoken
// even when two consoles release them: a later turn handed to a second
// console used to be published while the first was still publishing the
// earlier ones. A run nobody has confirmed for redeliver is handed out again,
// whole, to whichever console asks next; the controller input carries the
// turn's own ID, so one published twice is decided once.
//
// A turn marked dead is passed over rather than waited for. Nothing will ever
// fill it — transcription refused it outright — and the alternative is making
// the pilot behind it serve the full gap tolerance for a failure the console
// recorded seconds ago.
var sequenceTurns = redisgo.NewScript(`
local mode = ARGV[1]
local ordinal = tonumber(ARGV[2])
local now = tonumber(ARGV[5])
local redeliver = tonumber(ARGV[6])
local released = tonumber(redis.call('HGET', KEYS[1], 'released') or '0')
local confirmed = tonumber(redis.call('HGET', KEYS[1], 'confirmed') or tostring(released))
local handedAt = tonumber(redis.call('HGET', KEYS[1], 'handedAt') or '0')

if mode == 'offer' then
  if ordinal > released then
    redis.call('HSET', KEYS[1], 'turn:' .. ordinal, ARGV[3], 'wait:' .. ordinal, ARGV[4])
    redis.call('ZADD', KEYS[2], ordinal, ordinal)
  end
elseif mode == 'abandon' then
  -- A turn that arrived after all outranks a report that it failed.
  if ordinal > released and redis.call('HEXISTS', KEYS[1], 'turn:' .. ordinal) == 0 then
    redis.call('HSET', KEYS[1], 'dead:' .. ordinal, '1')
  end
elseif mode == 'assigned' then
  if ordinal > confirmed and ordinal <= released then
    for n = confirmed + 1, ordinal do
      redis.call('HDEL', KEYS[1], 'turn:' .. n)
    end
    confirmed = ordinal
    -- Progress: whoever is carrying the run is alive.
    handedAt = now
  end
end

-- Handed out with nothing to carry: a turn given up on or refused.
local function settle()
  while confirmed < released and redis.call('HEXISTS', KEYS[1], 'turn:' .. (confirmed + 1)) == 0 do
    confirmed = confirmed + 1
  end
end
settle()

local out = {}
local skipped = {}
local carrying = released > confirmed and handedAt + redeliver > now
if not carrying then
  -- Whatever was handed out and never assigned goes again, first.
  for n = confirmed + 1, released do
    local payload = redis.call('HGET', KEYS[1], 'turn:' .. n)
    if payload then
      out[#out + 1] = tostring(n)
      out[#out + 1] = payload
    end
  end
  if mode == 'sweep' then
    -- Give up on a turn that never arrived once the one behind it has waited
    -- long enough. Never before the deadline, so two consoles sweeping at once
    -- cannot skip a turn that was merely slow.
    local head = redis.call('ZRANGE', KEYS[2], 0, 0)
    if #head > 0 then
      local first = tonumber(head[1])
      local wait = tonumber(redis.call('HGET', KEYS[1], 'wait:' .. first) or '0')
      if first > released + 1 and wait ~= 0 and wait <= now then
        for missing = released + 1, first - 1 do
          skipped[#skipped + 1] = tostring(missing)
          redis.call('HDEL', KEYS[1], 'dead:' .. missing)
        end
        released = first - 1
      end
    end
  end
  while true do
    local next = released + 1
    local payload = redis.call('HGET', KEYS[1], 'turn:' .. next)
    if payload then
      out[#out + 1] = tostring(next)
      out[#out + 1] = payload
      redis.call('HDEL', KEYS[1], 'wait:' .. next)
      redis.call('ZREM', KEYS[2], next)
      released = next
    elseif redis.call('HGET', KEYS[1], 'dead:' .. next) then
      redis.call('HDEL', KEYS[1], 'dead:' .. next, 'wait:' .. next)
      redis.call('ZREM', KEYS[2], next)
      released = next
    else
      break
    end
  end
  if #out > 0 then
    handedAt = now
  end
  settle()
end

redis.call('HSET', KEYS[1], 'released', released, 'confirmed', confirmed, 'handedAt', handedAt)
redis.call('PEXPIRE', KEYS[1], ARGV[7])
redis.call('PEXPIRE', KEYS[2], ARGV[7])

-- When this flight next needs a sweep: its head of line running out of
-- patience, or the run being carried running out of time.
local waiting = nil
local head = redis.call('ZRANGE', KEYS[2], 0, 0)
if #head > 0 then
  waiting = tonumber(redis.call('HGET', KEYS[1], 'wait:' .. head[1]) or '0')
  if waiting == 0 then waiting = nil end
end
if released > confirmed then
  local due = handedAt + redeliver
  if waiting == nil or due < waiting then waiting = due end
end
if waiting == nil then waiting = '' else waiting = tostring(waiting) end
return {waiting, out, skipped}
`)

// SequencerStore is the Redis implementation of per-flight turn ordering.
type SequencerStore struct {
	redis  *Client
	linger time.Duration
	// redeliver is how long a run handed out may go unassigned before it is
	// handed out again: the console carrying it is taken to have failed.
	redeliver time.Duration
}

// sequencerRedeliver is as long as a consumer group waits before taking over
// another console's entry.
const sequencerRedeliver = 30 * time.Second

func NewSequencerStore(client *Client) *SequencerStore {
	return &SequencerStore{redis: client, linger: sequencerLinger, redeliver: sequencerRedeliver}
}

// run applies one change to a flight's run and settles the result.
func (s *SequencerStore) run(ctx context.Context, flightID, mode string, ordinal uint64, payload []byte, waitUntil, now time.Time) ([]routing.Released, error) {
	var wait int64
	if !waitUntil.IsZero() {
		wait = waitUntil.UnixMilli()
	}
	result, err := sequenceTurns.Run(ctx, s.redis.Raw(),
		[]string{s.turnsKey(flightID), s.parkedKey(flightID)},
		mode, strconv.FormatUint(ordinal, 10), payload, strconv.FormatInt(wait, 10),
		strconv.FormatInt(now.UnixMilli(), 10), s.redeliver.Milliseconds(), s.linger.Milliseconds(),
	).Slice()
	if err != nil {
		return nil, fmt.Errorf("redis sequencer: %s %s/%d: %w", mode, flightID, ordinal, err)
	}
	return s.settle(ctx, flightID, result)
}

func (s *SequencerStore) tag(flightID string) string {
	sum := sha256.Sum256([]byte(flightID))
	return "{" + hex.EncodeToString(sum[:]) + "}"
}

func (s *SequencerStore) turnsKey(flightID string) string {
	return s.redis.Key("turn-order", s.tag(flightID))
}

func (s *SequencerStore) parkedKey(flightID string) string {
	return s.redis.Key("turn-parked", s.tag(flightID))
}

// waitingKey indexes the flights with something parked, scored by when their
// head of line runs out of patience. Without it a flight that went quiet behind
// a failed turn would only be noticed if the pilot spoke again, which is exactly
// what they cannot do.
func (s *SequencerStore) waitingKey() string { return s.redis.Key("turn-waiting") }

func (s *SequencerStore) Offer(ctx context.Context, flightID string, ordinal uint64, payload []byte, waitUntil, now time.Time) ([]routing.Released, error) {
	if strings.TrimSpace(flightID) == "" || ordinal == 0 {
		return nil, errors.New("redis sequencer: flight and a non-zero ordinal are required")
	}
	// Indexed before the work, not after: a crash between the two must leave a
	// spurious entry that costs one wasted sweep, never a missing one that
	// leaves a pilot stuck behind a gap nobody is watching.
	_ = s.redis.Raw().ZAdd(ctx, s.waitingKey(),
		redisgo.Z{Score: float64(waitUntil.UnixMilli()), Member: flightID}).Err()

	return s.run(ctx, flightID, "offer", ordinal, payload, waitUntil, now)
}

// Assigned records that a released turn has reached its controller, or been
// found to need none, and hands out the next run once nothing earlier is
// still being carried.
func (s *SequencerStore) Assigned(ctx context.Context, flightID string, ordinal uint64, now time.Time) ([]routing.Released, error) {
	if strings.TrimSpace(flightID) == "" || ordinal == 0 {
		return nil, errors.New("redis sequencer: flight and a non-zero ordinal are required")
	}
	return s.run(ctx, flightID, "assigned", ordinal, nil, time.Time{}, now)
}

func (s *SequencerStore) Abandon(ctx context.Context, flightID string, ordinal uint64, now time.Time) ([]routing.Released, error) {
	if strings.TrimSpace(flightID) == "" || ordinal == 0 {
		return nil, errors.New("redis sequencer: flight and a non-zero ordinal are required")
	}
	return s.run(ctx, flightID, "abandon", ordinal, nil, time.Time{}, now)
}

func (s *SequencerStore) Sweep(ctx context.Context, now time.Time) ([]routing.Released, error) {
	due, err := s.redis.Raw().ZRangeArgs(ctx, redisgo.ZRangeArgs{
		Key: s.waitingKey(), ByScore: true,
		Start: "-inf", Stop: strconv.FormatInt(now.UnixMilli(), 10), Count: 64,
	}).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis sequencer: sweep: %w", err)
	}

	var all []routing.Released
	for _, flightID := range due {
		released, err := s.run(ctx, flightID, "sweep", 0, nil, time.Time{}, now)
		if err != nil {
			return nil, err
		}
		all = append(all, released...)
	}
	return all, nil
}

// settle decodes a script result and re-indexes the flight against its new head
// of line, removing it when nothing is parked any more.
func (s *SequencerStore) settle(ctx context.Context, flightID string, result []any) ([]routing.Released, error) {
	if len(result) < 2 {
		return nil, fmt.Errorf("redis sequencer: %s returned %d values", flightID, len(result))
	}
	waiting := fmt.Sprint(result[0])
	if waiting == "" || waiting == "0" {
		_ = s.redis.Raw().ZRem(ctx, s.waitingKey(), flightID).Err()
	} else if deadline, err := strconv.ParseInt(waiting, 10, 64); err == nil {
		_ = s.redis.Raw().ZAdd(ctx, s.waitingKey(),
			redisgo.Z{Score: float64(deadline), Member: flightID}).Err()
	}

	pairs, _ := result[1].([]any)
	var skipped []uint64
	if len(result) > 2 {
		values, _ := result[2].([]any)
		for _, value := range values {
			if ordinal, err := strconv.ParseUint(fmt.Sprint(value), 10, 64); err == nil {
				skipped = append(skipped, ordinal)
			}
		}
	}

	released := make([]routing.Released, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		ordinal, err := strconv.ParseUint(fmt.Sprint(pairs[i]), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("redis sequencer: %s released ordinal %v: %w", flightID, pairs[i], err)
		}
		released = append(released, routing.Released{
			FlightID: flightID, Ordinal: ordinal, Payload: []byte(fmt.Sprint(pairs[i+1])),
		})
	}
	// The skips are attributed to the turn they unblocked, which is the one
	// whose arrival order was actually affected.
	if len(released) > 0 {
		released[0].Skipped = skipped
	}
	return released, nil
}
