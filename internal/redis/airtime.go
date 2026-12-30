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

// claimAirtime takes a station's microphone, or refreshes the claim of the
// console that already holds it, so a drain spanning several transmissions does
// not lose the frequency partway.
var claimAirtime = redisgo.NewScript(`
local held = redis.call('GET', KEYS[1])
if held and held ~= ARGV[1] then
  return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

// releaseAirtime deletes the claim only while this console still holds it, so a
// console that has lost the station cannot release another's.
var releaseAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return 0
end
return redis.call('DEL', KEYS[1])
`)

// nextAirtime reads the front of a station's queue, but only for the console
// that holds the station. Where the front is for separation and the station has
// said its run of those, it is the first routine transmission instead.
//
// The check and the read are one script because a lease that lapsed between
// them would let two consoles transmit on one frequency.
var nextAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return {0, ''}
end
local front = redis.call('ZRANGE', KEYS[2], 0, 0, 'WITHSCORES')
if #front == 0 then
  return {1, ''}
end
if tonumber(front[2]) >= tonumber(ARGV[2]) and tonumber(front[2]) < tonumber(ARGV[3]) and
    tonumber(redis.call('GET', KEYS[4]) or '0') >= tonumber(ARGV[4]) then
  local routine = redis.call('ZRANGEBYSCORE', KEYS[2], ARGV[3], '+inf', 'WITHSCORES', 'LIMIT', 0, 1)
  if #routine > 0 then
    front = routine
  end
end
local body = redis.call('HGET', KEYS[3], front[1])
if not body then
  redis.call('ZREM', KEYS[2], front[1])
  return {1, ''}
end
return {1, body, front[2], redis.call('HGET', KEYS[3], ARGV[5] .. front[1]) or ''}
`)

// settleAirtime records what becomes of a transmission in line, for the holder
// only and once, with when that was. It touches nothing but the station's own
// keys: what it says is to be published is on another key, and is published
// after (Publish).
var settleAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] or not redis.call('ZSCORE', KEYS[2], ARGV[2]) or
    redis.call('HEXISTS', KEYS[3], ARGV[3]) == 1 then
  return 0
end
local now = redis.call('TIME')
local at = now[1] * 1000 + math.floor(now[2] / 1000)
redis.call('HSET', KEYS[3], ARGV[3], string.format('%.0f', at) .. ' ' .. ARGV[4])
return at
`)

// separationsInLine is the bodies of what is in the separation part of a
// station's queue, for the holder only.
var separationsInLine = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return {}
end
local bodies = {}
for _, id in ipairs(redis.call('ZRANGEBYSCORE', KEYS[2], ARGV[2], '(' .. ARGV[3])) do
  bodies[#bodies + 1] = redis.call('HGET', KEYS[3], id) or nil
end
return bodies
`)

// inLineForFlight is the bodies of what is in a station's queue for one flight, in
// order, for the holder only.
var inLineForFlight = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return {}
end
local bodies = {}
for _, id in ipairs(redis.call('ZRANGE', KEYS[2], 0, -1)) do
  local body = redis.call('HGET', KEYS[3], id)
  local ok, waiting = pcall(cjson.decode, body or '{}')
  if ok and waiting.decided and waiting.decided.flight_id == ARGV[2] then
    bodies[#bodies + 1] = body
  end
end
return bodies
`)

// spokenAirtime removes one transmission from the queue and records that it was
// said, for the holder only. It also counts the separation instructions taken out
// in a row, which a routine transmission ends. One carried up the line by a
// separation instruction, or an alert, does neither.
var spokenAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return 0
end
local place = tonumber(redis.call('ZSCORE', KEYS[2], ARGV[2]) or '0')
if place >= tonumber(ARGV[5]) then
  redis.call('DEL', KEYS[5])
elseif place >= tonumber(ARGV[4]) then
  local ok, body = pcall(cjson.decode, redis.call('HGET', KEYS[3], ARGV[2]) or '{}')
  if ok and body.duty == tonumber(ARGV[6]) then
    redis.call('INCR', KEYS[5])
    redis.call('PEXPIRE', KEYS[5], ARGV[3])
  end
end
redis.call('ZREM', KEYS[2], ARGV[2])
redis.call('HDEL', KEYS[3], ARGV[2], ARGV[7])
redis.call('SADD', KEYS[4], ARGV[2])
redis.call('PEXPIRE', KEYS[4], ARGV[3])
return 1
`)

// waitAirtime queues one transmission, once, and never again after it has been
// said.
//
// ZADD NX leaves an existing entry where it is, so an outcome redelivered by
// the stream keeps its place in the queue.
//
// The said set covers the other case: two consoles working one station can each
// produce the same outcome, and the second may arrive after the first has been
// transmitted and dequeued. It is kept for as long as an unsaid transmission
// would be.
//
// A separation instruction carries what was decided earlier for its aircraft
// up the line with it, in the order it was in, a fraction of a millisecond
// ahead each. Only when it joins the line: on a redelivery, what was decided
// after it could be there too. An advisory to an aircraft the console flies
// tells it to do nothing, and stays. "Contact Tower" for an empty runway
// (transmission.Waiting.Leads) does the same: said before an older taxi, it would send the
// pilot off the channel without it. What is ahead of it already stays where it is.
var waitAirtime = redisgo.NewScript(`
if redis.call('SISMEMBER', KEYS[3], ARGV[1]) == 1 then
  return 0
end
local joined = redis.call('ZADD', KEYS[1], 'NX', ARGV[2], ARGV[1])
redis.call('HSETNX', KEYS[2], ARGV[1], ARGV[3])
redis.call('PEXPIRE', KEYS[1], ARGV[4])
redis.call('PEXPIRE', KEYS[2], ARGV[4])
if joined == 1 and ARGV[5] ~= '' then
  local waiting = redis.call('ZRANGEBYSCORE', KEYS[1], ARGV[7], '(' .. ARGV[8], 'WITHSCORES')
  local earlier = {}
  for i = 1, #waiting, 2 do
    local ok, body = pcall(cjson.decode, redis.call('HGET', KEYS[2], waiting[i]) or '{}')
    if ok and body.decided and body.decided.flight_id == ARGV[5] and
        tonumber(waiting[i + 1]) > tonumber(ARGV[2]) and
        tonumber(waiting[i + 1]) % tonumber(ARGV[7]) <= tonumber(ARGV[6]) then
      earlier[#earlier + 1] = waiting[i]
    end
  end
  for i, id in ipairs(earlier) do
    redis.call('ZADD', KEYS[1], string.format('%.6f', tonumber(ARGV[2]) - (#earlier - i + 1) / 64), id)
  end
end
return 1
`)

// AirtimeStore is the Redis implementation of one station's frequency.
//
// A station is a queue as well as a lease because order matters: a safety alert
// that arrives while an ordinary instruction is going out has to go next. The
// queue is scored by duty first and by the time of the turn behind it second,
// so within one duty pilots are answered in the order they called.
type AirtimeStore struct {
	redis *Client
	// streams is where Settle publishes.
	streams *Streams
	// retain is how long an unspoken transmission stays in line before the
	// queue itself lapses. It only bounds what a station nobody hosts leaves
	// behind.
	retain time.Duration
}

// DefaultAirtimeRetention is how long a queued transmission outlives the
// console that queued it: long enough that a restarted console still says what
// it owed, short enough that an abandoned station does not keep stale
// transmissions.
const DefaultAirtimeRetention = 10 * time.Minute

func NewAirtimeStore(client *Client, retain time.Duration) *AirtimeStore {
	if retain <= 0 {
		retain = DefaultAirtimeRetention
	}
	return &AirtimeStore{redis: client, streams: NewStreams(client), retain: retain}
}

func stationTag(station string) string {
	return strings.ToUpper(strings.TrimSpace(station))
}

func (s *AirtimeStore) leaseKey(station string) string {
	return s.redis.Key("airtime-lease", stationTag(station))
}

func (s *AirtimeStore) queueKey(station string) string {
	return s.redis.Key("airtime-queue", stationTag(station))
}

func (s *AirtimeStore) bodyKey(station string) string {
	return s.redis.Key("airtime-body", stationTag(station))
}

// settledPrefix begins the field of the body key that says what was settled
// about a transmission, beside its words so the two last exactly as long.
const settledPrefix = "settled:"

// saidKey is the set of transmissions this station has already made. It is kept
// as long as an unsaid transmission would be, which is how long a redelivery
// can plausibly still arrive.
func (s *AirtimeStore) saidKey(station string) string {
	return s.redis.Key("airtime-said", stationTag(station))
}

// runKey is how many separation instructions a station has said since its last
// routine transmission.
func (s *AirtimeStore) runKey(station string) string {
	return s.redis.Key("airtime-separations", stationTag(station))
}

// score orders the queue by duty first, then by when the turn behind it
// happened.
//
// Both fit exactly in a float64: a duty is a small integer and the time is
// milliseconds since the epoch, so scores stay on the order of 1e13, far below
// the 9e15 above which a float64 cannot represent every integer.
//
// DutySeparation sits half way between the first two duties, where a console
// that has never heard of it finds it in the right place.
func score(duty transmission.Duty, at time.Time) float64 {
	if duty == transmission.DutySeparation {
		return separationFloor + float64(at.UnixMilli())
	}
	return float64(duty)*routineFloor + float64(at.UnixMilli())
}

// Where the parts of a station's queue begin: separation instructions with what
// they carry, routine transmissions, and advisories to the console's aircraft.
const (
	separationFloor = 0.5e13
	routineFloor    = 1e13
	advisoryFloor   = float64(transmission.DutySimulatedAdvisory) * routineFloor
)

func number(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

func (s *AirtimeStore) Wait(ctx context.Context, waiting transmission.Waiting) error {
	if err := waiting.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(waiting)
	if err != nil {
		return fmt.Errorf("redis airtime: encode %s: %w", waiting.ID, err)
	}
	carriesFor := ""
	if waiting.Duty == transmission.DutySeparation || waiting.Leads {
		carriesFor = waiting.Decided.FlightID
	}
	err = waitAirtime.Run(ctx, s.redis.Raw(),
		[]string{s.queueKey(waiting.Station), s.bodyKey(waiting.Station), s.saidKey(waiting.Station)},
		waiting.ID,
		number(score(waiting.Duty, waiting.QueuedAt)),
		string(body),
		s.retain.Milliseconds(),
		carriesFor, waiting.Decided.OccurredAt.UnixMilli(), number(routineFloor), number(advisoryFloor),
	).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis airtime: queue %s for %s: %w", waiting.ID, waiting.Station, err)
	}
	// Written outside the script because the index is facility-wide and the
	// script is confined to one station's slot. If this write is lost, the
	// transmission is still queued and the console that queued it can drain it.
	if err := s.redis.Raw().ZAdd(ctx, s.indexKey(), redisgo.Z{
		Score: float64(time.Now().UnixMilli()), Member: waiting.Station,
	}).Err(); err != nil {
		return fmt.Errorf("redis airtime: index %s: %w", waiting.Station, err)
	}
	return nil
}

// indexKey is every station something has been queued for, scored by when it
// last was.
func (s *AirtimeStore) indexKey() string { return s.redis.Key("airtime-stations") }

// Lined is every station with a transmission waiting, whoever queued it. A
// station is forgotten once nothing has been queued for it for as long as a
// queue is kept.
func (s *AirtimeStore) Lined(ctx context.Context) ([]string, error) {
	cutoff := strconv.FormatInt(time.Now().Add(-s.retain).UnixMilli(), 10)
	if err := s.redis.Raw().ZRemRangeByScore(ctx, s.indexKey(), "-inf", "("+cutoff).Err(); err != nil {
		return nil, fmt.Errorf("redis airtime: prune the station index: %w", err)
	}
	stations, err := s.redis.Raw().ZRange(ctx, s.indexKey(), 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("redis airtime: read the station index: %w", err)
	}
	if len(stations) == 0 {
		return nil, nil
	}
	pipe := s.redis.Raw().Pipeline()
	counts := make([]*redisgo.IntCmd, len(stations))
	for i, station := range stations {
		counts[i] = pipe.ZCard(ctx, s.queueKey(station))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis airtime: count %d station queues: %w", len(stations), err)
	}
	lined := stations[:0]
	for i, station := range stations {
		if counts[i].Val() > 0 {
			lined = append(lined, station)
		}
	}
	return lined, nil
}

var _ transmission.Lined = (*AirtimeStore)(nil)

func (s *AirtimeStore) Claim(ctx context.Context, station, consumer string, lease time.Duration) (bool, error) {
	if strings.TrimSpace(station) == "" || strings.TrimSpace(consumer) == "" {
		return false, errors.New("redis airtime: a claim needs a station and a consumer")
	}
	if lease <= 0 {
		return false, fmt.Errorf("redis airtime: claim on %s needs a lease", station)
	}
	held, err := claimAirtime.Run(ctx, s.redis.Raw(), []string{s.leaseKey(station)},
		consumer, lease.Milliseconds()).Int64()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return false, fmt.Errorf("redis airtime: claim %s: %w", station, err)
	}
	return held == 1, nil
}

func (s *AirtimeStore) Next(ctx context.Context, station, consumer string) (transmission.Waiting, bool, error) {
	result, err := nextAirtime.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station), s.runKey(station)},
		consumer, number(separationFloor), number(routineFloor), transmission.MostSeparationsRunning, settledPrefix).Slice()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return transmission.Waiting{}, false, fmt.Errorf("redis airtime: read %s: %w", station, err)
	}
	if len(result) < 2 {
		return transmission.Waiting{}, false, fmt.Errorf("redis airtime: read %s returned %d values", station, len(result))
	}
	if holds, _ := result[0].(int64); holds != 1 {
		// The lease lapsed or was taken, so another console may be working this
		// frequency. Say nothing.
		return transmission.Waiting{}, false, nil
	}
	body := fmt.Sprint(result[1])
	if body == "" {
		return transmission.Waiting{}, false, nil
	}
	var waiting transmission.Waiting
	if err := json.Unmarshal([]byte(body), &waiting); err != nil {
		return transmission.Waiting{}, false, fmt.Errorf("redis airtime: decode a queued transmission on %s: %w", station, err)
	}
	if len(result) > 2 {
		place, err := strconv.ParseFloat(fmt.Sprint(result[2]), 64)
		if err != nil {
			return transmission.Waiting{}, false, fmt.Errorf("redis airtime: read a place in line on %s: %w", station, err)
		}
		if place >= separationFloor && place < routineFloor {
			// Carried up the line, it is said with the duty of what carried it.
			waiting.Duty = transmission.DutySeparation
		}
	}
	if len(result) > 3 && result[3] != "" {
		settled, err := readSettlement(fmt.Sprint(result[3]))
		if err != nil {
			return transmission.Waiting{}, false, fmt.Errorf("redis airtime: decode what was settled of %s on %s: %w", waiting.ID, station, err)
		}
		waiting.Settled = &settled
	}
	return waiting, true, nil
}

func (s *AirtimeStore) Separations(ctx context.Context, station, consumer string) ([]transmission.Waiting, error) {
	bodies, err := separationsInLine.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station)},
		consumer, number(separationFloor), number(routineFloor)).StringSlice()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis airtime: read the separation instructions on %s: %w", station, err)
	}
	var out []transmission.Waiting
	for _, body := range bodies {
		var waiting transmission.Waiting
		// One that cannot be read is reported when it is reached (Next). One
		// carried here keeps its own duty, and is not for separation.
		if json.Unmarshal([]byte(body), &waiting) == nil && waiting.Duty == transmission.DutySeparation {
			out = append(out, waiting)
		}
	}
	return out, nil
}

func (s *AirtimeStore) InLineFor(ctx context.Context, station, consumer, flightID string) ([]transmission.Waiting, error) {
	bodies, err := inLineForFlight.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station)}, consumer, flightID).StringSlice()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis airtime: read what is in line for %s on %s: %w", flightID, station, err)
	}
	var out []transmission.Waiting
	for _, body := range bodies {
		var waiting transmission.Waiting
		if err := json.Unmarshal([]byte(body), &waiting); err != nil {
			continue // reported when it is reached (Next)
		}
		out = append(out, waiting)
	}
	return out, nil
}

// readSettlement reads a settlement as settleAirtime writes it.
func readSettlement(kept string) (transmission.Settlement, error) {
	var settlement transmission.Settlement
	at, body, _ := strings.Cut(kept, " ")
	millis, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return settlement, err
	}
	err = json.Unmarshal([]byte(body), &settlement)
	settlement.At = time.UnixMilli(millis)
	return settlement, err
}

func (s *AirtimeStore) Settle(ctx context.Context, station, consumer, id string, settlement transmission.Settlement) (transmission.Settlement, bool, error) {
	if err := settlement.Envelope.Validate(); err != nil {
		return settlement, false, err
	}
	body, err := json.Marshal(settlement)
	if err != nil {
		return settlement, false, fmt.Errorf("redis airtime: encode what becomes of %s: %w", id, err)
	}
	at, err := settleAirtime.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station)},
		consumer, id, settledPrefix+id, string(body)).Int64()
	if err != nil {
		return settlement, false, fmt.Errorf("redis airtime: settle %s on %s as %s: %w", id, station, settlement.Fate, err)
	}
	settlement.At = time.UnixMilli(at)
	return settlement, at != 0, nil
}

func (s *AirtimeStore) Publish(ctx context.Context, settlement transmission.Settlement) (bool, error) {
	if settlement.Fate != transmission.FateSaid {
		_, err := s.streams.Publish(ctx, settlement.Stream, settlement.Envelope)
		return err == nil, err
	}
	return s.streams.publishOnce(ctx, settlement.Stream, settlement.Envelope, settlement.At)
}

func (s *AirtimeStore) Spoken(ctx context.Context, station, consumer, id string) error {
	err := spokenAirtime.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station), s.saidKey(station), s.runKey(station)},
		consumer, id, s.retain.Milliseconds(),
		number(separationFloor), number(routineFloor), int(transmission.DutySeparation), settledPrefix+id).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis airtime: clear %s on %s: %w", id, station, err)
	}
	return nil
}

func (s *AirtimeStore) Yield(ctx context.Context, station, consumer string) error {
	err := releaseAirtime.Run(ctx, s.redis.Raw(), []string{s.leaseKey(station)}, consumer).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis airtime: release %s: %w", station, err)
	}
	return nil
}
