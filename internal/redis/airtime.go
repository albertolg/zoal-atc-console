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

// claimAirtime takes a station's microphone, and lets its holder keep it.
//
// The holder retaking its own claim is what makes a drain that spans several
// transmissions safe: it refreshes rather than competing with itself, so a
// station with a long queue does not lose the frequency halfway down it.
var claimAirtime = redisgo.NewScript(`
local held = redis.call('GET', KEYS[1])
if held and held ~= ARGV[1] then
  return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

// releaseAirtime is the same compare-and-set in reverse: a console that has
// already lost the station must not put down a microphone somebody else picked
// up.
var releaseAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return 0
end
return redis.call('DEL', KEYS[1])
`)

// nextAirtime reads the front of a station's queue, but only for the console
// that holds the station.
//
// The check and the read are one operation on purpose. A console whose lease
// lapsed between the two would otherwise transmit on a frequency somebody else
// is already speaking on, which is the exact thing this is here to prevent.
var nextAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return {0, ''}
end
local front = redis.call('ZRANGE', KEYS[2], 0, 0)
if #front == 0 then
  return {1, ''}
end
local body = redis.call('HGET', KEYS[3], front[1])
if not body then
  redis.call('ZREM', KEYS[2], front[1])
  return {1, ''}
end
return {1, body}
`)

// spokenAirtime takes one transmission out of the line and remembers that it
// went out, for the holder only.
var spokenAirtime = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return 0
end
redis.call('ZREM', KEYS[2], ARGV[2])
redis.call('HDEL', KEYS[3], ARGV[2])
redis.call('SADD', KEYS[4], ARGV[2])
redis.call('PEXPIRE', KEYS[4], ARGV[3])
return 1
`)

// waitAirtime puts one transmission in line, once, and never again once it has
// been said.
//
// ZADD with GT would move an entry later; NX leaves an existing one where it
// is. That is deliberate: an outcome redelivered by the stream is the same
// words, and re-scoring it would send it to the back of a queue it was already
// waiting in.
//
// The already-said check is the other half of the same idea, and it is the half
// that was missing. Two consoles working one station both produce an outcome
// for one world change, and they do not arrive together: the first was said and
// taken out of the queue two hundred milliseconds before the second was
// offered, so nothing was left to recognise it by and a pilot heard "contact
// Tower" twice. What has been said is now remembered for as long as an unsaid
// transmission would have been kept.
var waitAirtime = redisgo.NewScript(`
if redis.call('SISMEMBER', KEYS[3], ARGV[1]) == 1 then
  return 0
end
redis.call('ZADD', KEYS[1], 'NX', ARGV[2], ARGV[1])
redis.call('HSETNX', KEYS[2], ARGV[1], ARGV[3])
redis.call('PEXPIRE', KEYS[1], ARGV[4])
redis.call('PEXPIRE', KEYS[2], ARGV[4])
return 1
`)

// AirtimeStore is the Redis implementation of one station's frequency.
//
// A station is a queue and a lease rather than a lock alone, because ordering
// is half of what it is for: a safety alert that arrives while an ordinary
// instruction is going out has to go next, not last. The queue is scored by
// duty first and by when the turn behind it happened second, so within one
// duty the frequency answers pilots in the order they called.
type AirtimeStore struct {
	redis *Client
	// retain is how long an unspoken transmission stays in line before the
	// queue itself lapses. It bounds a station nobody is hosting any more;
	// nothing depends on it firing.
	retain time.Duration
}

// DefaultAirtimeRetention is how long a queued transmission outlives the
// console that queued it. Long enough that a restart says what it owed, short
// enough that a decommissioned position does not hoard words nobody wants.
const DefaultAirtimeRetention = 10 * time.Minute

func NewAirtimeStore(client *Client, retain time.Duration) *AirtimeStore {
	if retain <= 0 {
		retain = DefaultAirtimeRetention
	}
	return &AirtimeStore{redis: client, retain: retain}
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

// saidKey is what this station has already transmitted. It is kept for the same
// window an unsaid transmission would have been, because that is how long a
// redelivery of it can plausibly still arrive.
func (s *AirtimeStore) saidKey(station string) string {
	return s.redis.Key("airtime-said", stationTag(station))
}

// score orders the queue: duty first, then when the turn behind it happened.
//
// Both fit exactly in a float64. A duty is a small integer and the time is
// milliseconds since the epoch, so the largest score this produces is about
// 1.2e13 against the 9e15 above which a float64 stops counting whole numbers
// one at a time.
func score(duty transmission.Duty, at time.Time) float64 {
	return float64(duty)*1e13 + float64(at.UnixMilli())
}

func (s *AirtimeStore) Wait(ctx context.Context, waiting transmission.Waiting) error {
	if err := waiting.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(waiting)
	if err != nil {
		return fmt.Errorf("redis airtime: encode %s: %w", waiting.ID, err)
	}
	err = waitAirtime.Run(ctx, s.redis.Raw(),
		[]string{s.queueKey(waiting.Station), s.bodyKey(waiting.Station), s.saidKey(waiting.Station)},
		waiting.ID,
		strconv.FormatFloat(score(waiting.Duty, waiting.QueuedAt), 'f', -1, 64),
		string(body),
		s.retain.Milliseconds(),
	).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis airtime: queue %s for %s: %w", waiting.ID, waiting.Station, err)
	}
	// Written after the line rather than inside the script, because the
	// index is facility-wide and the script is one station's slot. A
	// transmission in line and not in the index is what every console had
	// before the index: drained by the console that queued it.
	if err := s.redis.Raw().ZAdd(ctx, s.indexKey(), redisgo.Z{
		Score: float64(time.Now().UnixMilli()), Member: waiting.Station,
	}).Err(); err != nil {
		return fmt.Errorf("redis airtime: index %s: %w", waiting.Station, err)
	}
	return nil
}

// indexKey is every station something has been put in line for, scored by
// when it last was.
func (s *AirtimeStore) indexKey() string { return s.redis.Key("airtime-stations") }

// Lined is every station with a transmission waiting, whoever put it there.
// A station is forgotten once nothing has been queued for it for as long as a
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
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station)},
		consumer).Slice()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return transmission.Waiting{}, false, fmt.Errorf("redis airtime: read %s: %w", station, err)
	}
	if len(result) != 2 {
		return transmission.Waiting{}, false, fmt.Errorf("redis airtime: read %s returned %d values", station, len(result))
	}
	if holds, _ := result[0].(int64); holds != 1 {
		// The lease lapsed or was taken. Saying nothing is right: somebody else
		// is working this frequency.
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
	return waiting, true, nil
}

func (s *AirtimeStore) Spoken(ctx context.Context, station, consumer, id string) error {
	err := spokenAirtime.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(station), s.queueKey(station), s.bodyKey(station), s.saidKey(station)},
		consumer, id, s.retain.Milliseconds()).Err()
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
