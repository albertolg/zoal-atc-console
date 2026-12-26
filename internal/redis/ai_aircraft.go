package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// keepAircraft writes one AI aircraft's state unless a newer fleet epoch has
// already written it, so a console that lost the fleet without noticing cannot
// move an aircraft back.
var keepAircraft = redisgo.NewScript(`
local held = redis.call('HGET', KEYS[1], 'epoch')
if held and tonumber(held) > tonumber(ARGV[1]) then
  return 0
end
redis.call('HSET', KEYS[1], 'epoch', ARGV[1], 'body', ARGV[2], 'savedAt', ARGV[3])
redis.call('PEXPIRE', KEYS[1], ARGV[4])
redis.call('SADD', KEYS[2], ARGV[5])
return 1
`)

// dropAircraft forgets one, under the same fence.
var dropAircraft = redisgo.NewScript(`
local held = redis.call('HGET', KEYS[1], 'epoch')
if held and tonumber(held) > tonumber(ARGV[1]) then
  return 0
end
redis.call('DEL', KEYS[1])
redis.call('SREM', KEYS[2], ARGV[2])
return 1
`)

// KeptAircraft is one AI aircraft's state as the fleet last saved it.
type KeptAircraft struct {
	FlightID string
	// Epoch is the fleet lease's epoch the state was saved under.
	Epoch   uint64
	Body    []byte
	SavedAt time.Time
}

// AIAircraftStore keeps every AI aircraft the fleet flies, so whichever console
// holds the fleet next resumes each one from where it was.
//
// The index and the records share one hash tag because the epoch fence updates
// both in one script. The fleet is small enough to fit in one slot.
type AIAircraftStore struct {
	redis *Client
	ttl   time.Duration
}

// NewAIAircraftStore keeps each aircraft for ttl after it was last saved: past
// that, nobody flew it on and it is not worth resuming.
func NewAIAircraftStore(client *Client, ttl time.Duration) (*AIAircraftStore, error) {
	if client == nil || ttl <= 0 {
		return nil, errors.New("redis aircraft: a store needs a client and a TTL")
	}
	return &AIAircraftStore{redis: client, ttl: ttl}, nil
}

func (s *AIAircraftStore) key(flightID string) string {
	return s.redis.Key("ai-aircraft", "{fleet}", flightID)
}
func (s *AIAircraftStore) indexKey() string { return s.redis.Key("ai-aircraft", "{fleet}") }

// Save writes one aircraft under the fleet epoch, and reports whether it was
// written: false is a newer fleet holder's aircraft now.
func (s *AIAircraftStore) Save(ctx context.Context, flightID string, epoch uint64, body []byte, at time.Time) (bool, error) {
	if strings.TrimSpace(flightID) == "" || epoch == 0 {
		return false, errors.New("redis aircraft: a save needs a flight and an epoch")
	}
	written, err := keepAircraft.Run(ctx, s.redis.Raw(), []string{s.key(flightID), s.indexKey()},
		epoch, body, at.UnixMilli(), s.ttl.Milliseconds(), flightID).Int()
	if err != nil {
		return false, fmt.Errorf("redis aircraft: save %s: %w", flightID, err)
	}
	return written == 1, nil
}

// Drop forgets one aircraft that left, unless a newer fleet holder has it.
func (s *AIAircraftStore) Drop(ctx context.Context, flightID string, epoch uint64) error {
	if err := dropAircraft.Run(ctx, s.redis.Raw(), []string{s.key(flightID), s.indexKey()},
		epoch, flightID).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis aircraft: drop %s: %w", flightID, err)
	}
	return nil
}

// Kept is whether an aircraft is still kept for somebody to fly on.
func (s *AIAircraftStore) Kept(ctx context.Context, flightID string) (bool, error) {
	n, err := s.redis.Raw().Exists(ctx, s.key(flightID)).Result()
	if err != nil {
		return false, fmt.Errorf("redis aircraft: is %s kept: %w", flightID, err)
	}
	return n == 1, nil
}

// Get is one aircraft as it was last saved, false for one not kept.
func (s *AIAircraftStore) Get(ctx context.Context, flightID string) (KeptAircraft, bool, error) {
	fields, err := s.redis.Raw().HGetAll(ctx, s.key(flightID)).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return KeptAircraft{}, false, fmt.Errorf("redis aircraft: load %s: %w", flightID, err)
	}
	if len(fields) == 0 {
		return KeptAircraft{}, false, nil
	}
	epoch, _ := strconv.ParseUint(fields["epoch"], 10, 64)
	saved, _ := strconv.ParseInt(fields["savedAt"], 10, 64)
	return KeptAircraft{FlightID: flightID, Epoch: epoch, Body: []byte(fields["body"]),
		SavedAt: time.UnixMilli(saved)}, true, nil
}

// Load is every aircraft kept. One whose record has lapsed leaves the index.
func (s *AIAircraftStore) Load(ctx context.Context) ([]KeptAircraft, error) {
	ids, err := s.redis.Raw().SMembers(ctx, s.indexKey()).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis aircraft: list: %w", err)
	}
	out := make([]KeptAircraft, 0, len(ids))
	for _, id := range ids {
		aircraft, found, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if !found {
			_ = s.redis.Raw().SRem(ctx, s.indexKey(), id).Err()
			continue
		}
		out = append(out, aircraft)
	}
	return out, nil
}

// requestsKept is how long an operator's request to the fleet waits for a
// holder to carry it out: long enough for the fleet to change hands, short
// enough that a request nobody took is not carried out unexpectedly much later.
const requestsKept = 5 * time.Minute

func (s *AIAircraftStore) requestsKey() string {
	return s.redis.Key("ai-aircraft", "{fleet}", "requests")
}

// Request puts an operator's request in line for whichever console flies the
// fleet: an HTTP call lands on any console behind the load balancer, and only
// the holder can board or remove an aircraft.
func (s *AIAircraftStore) Request(ctx context.Context, body []byte) error {
	pipe := s.redis.Raw().TxPipeline()
	pipe.LPush(ctx, s.requestsKey(), body)
	pipe.PExpire(ctx, s.requestsKey(), requestsKept)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis aircraft: request: %w", err)
	}
	return nil
}

// NextRequest takes the oldest request waiting, if any. It is delivered at most
// once: if the holder dies carrying it out the request is lost, and the
// operator has to ask again.
func (s *AIAircraftStore) NextRequest(ctx context.Context) ([]byte, bool, error) {
	body, err := s.redis.Raw().RPop(ctx, s.requestsKey()).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("redis aircraft: next request: %w", err)
	}
	return body, true, nil
}
