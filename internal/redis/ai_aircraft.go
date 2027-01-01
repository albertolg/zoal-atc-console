package redis

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// keepAircraft writes one AI aircraft's state unless a newer epoch has already
// written it, so a console that lost the aircraft without noticing cannot move it
// back. Where it is goes into one hash beside them all, which a console reads
// whole in one trip (Listed).
var keepAircraft = redisgo.NewScript(`
local held = redis.call('HGET', KEYS[1], 'epoch')
if held and tonumber(held) > tonumber(ARGV[1]) then
  return 0
end
redis.call('HSET', KEYS[1], 'epoch', ARGV[1], 'body', ARGV[2], 'savedAt', ARGV[3])
redis.call('PEXPIRE', KEYS[1], ARGV[4])
redis.call('SADD', KEYS[2], ARGV[5])
if ARGV[6] == '' then
  redis.call('HDEL', KEYS[3], ARGV[5])
else
  redis.call('HSET', KEYS[3], ARGV[5], ARGV[6])
  redis.call('PEXPIRE', KEYS[3], ARGV[4])
end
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
redis.call('HDEL', KEYS[3], ARGV[2])
return 1
`)

// KeptAircraft is one AI aircraft's state as the fleet last saved it.
type KeptAircraft struct {
	FlightID string
	// Epoch is the one the state was saved under: a save under an older one is
	// refused.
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
func (s *AIAircraftStore) whereKey() string { return s.redis.Key("ai-aircraft", "{fleet}", "where") }

// keys is what the scripts for one aircraft work on.
func (s *AIAircraftStore) keys(flightID string) []string {
	return []string{s.key(flightID), s.indexKey(), s.whereKey()}
}

// Save writes one aircraft under an epoch, and reports whether it was written:
// false is a newer holder's aircraft now. where is the little of it every console
// reads (Listed); nil lists it with nothing.
func (s *AIAircraftStore) Save(ctx context.Context, flightID string, epoch uint64, body, where []byte, at time.Time) (bool, error) {
	if strings.TrimSpace(flightID) == "" || epoch == 0 {
		return false, errors.New("redis aircraft: a save needs a flight and an epoch")
	}
	written, err := keepAircraft.Run(ctx, s.redis.Raw(), s.keys(flightID),
		epoch, body, at.UnixMilli(), s.ttl.Milliseconds(), flightID, where).Int()
	if err != nil {
		return false, fmt.Errorf("redis aircraft: save %s: %w", flightID, err)
	}
	return written == 1, nil
}

// Drop forgets one aircraft that left, unless a newer holder has it.
func (s *AIAircraftStore) Drop(ctx context.Context, flightID string, epoch uint64) error {
	if err := dropAircraft.Run(ctx, s.redis.Raw(), s.keys(flightID),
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
	kept, err := s.GetAll(ctx, []string{flightID})
	if err != nil || len(kept) == 0 {
		return KeptAircraft{}, false, err
	}
	return kept[0], true, nil
}

// GetAll is Get for several in one round trip. One whose record has lapsed is left
// out, and leaves the list.
func (s *AIAircraftStore) GetAll(ctx context.Context, flightIDs []string) ([]KeptAircraft, error) {
	if len(flightIDs) == 0 {
		return nil, nil
	}
	pipe := s.redis.Raw().Pipeline()
	records := make([]*redisgo.MapStringStringCmd, len(flightIDs))
	for i, id := range flightIDs {
		records[i] = pipe.HGetAll(ctx, s.key(id))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis aircraft: load %d: %w", len(flightIDs), err)
	}
	out := make([]KeptAircraft, 0, len(flightIDs))
	var lapsed []string
	for i, id := range flightIDs {
		fields := records[i].Val()
		if len(fields) == 0 {
			lapsed = append(lapsed, id)
			continue
		}
		epoch, _ := strconv.ParseUint(fields["epoch"], 10, 64)
		saved, _ := strconv.ParseInt(fields["savedAt"], 10, 64)
		out = append(out, KeptAircraft{FlightID: id, Epoch: epoch, Body: []byte(fields["body"]), SavedAt: time.UnixMilli(saved)})
	}
	if len(lapsed) > 0 {
		pipe := s.redis.Raw().Pipeline()
		pipe.SRem(ctx, s.indexKey(), lapsed)
		pipe.HDel(ctx, s.whereKey(), lapsed...)
		_, _ = pipe.Exec(ctx)
	}
	return out, nil
}

// Listed is every aircraft kept and where its last save said it was, in one round
// trip. One saved without that, as a console of an earlier build saves it, has
// nothing there and has to be read (GetAll).
func (s *AIAircraftStore) Listed(ctx context.Context) (map[string][]byte, error) {
	pipe := s.redis.Raw().Pipeline()
	ids, where := pipe.SMembers(ctx, s.indexKey()), pipe.HGetAll(ctx, s.whereKey())
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis aircraft: list: %w", err)
	}
	out := make(map[string][]byte, len(ids.Val()))
	for _, id := range ids.Val() {
		out[id] = nil
		if at, found := where.Val()[id]; found {
			out[id] = []byte(at)
		}
	}
	return out, nil
}

// Load is every aircraft kept.
func (s *AIAircraftStore) Load(ctx context.Context) ([]KeptAircraft, error) {
	ids, err := s.redis.Raw().SMembers(ctx, s.indexKey()).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis aircraft: list: %w", err)
	}
	return s.GetAll(ctx, ids)
}

// requestsKept is how long an operator's request to the fleet waits for a
// holder to carry it out: long enough for the fleet to change hands, short
// enough that a request nobody took is not carried out unexpectedly much later.
const requestsKept = 5 * time.Minute

func (s *AIAircraftStore) requestsKey() string {
	return s.redis.Key("ai-aircraft", "{fleet}", "requests")
}

// Request puts an operator's request in line for whichever console can carry it
// out: an HTTP call lands on any console behind the load balancer, and only the one
// that flies an aircraft, or the field it is to stand at, can board or remove it.
func (s *AIAircraftStore) Request(ctx context.Context, body []byte) error {
	pipe := s.redis.Raw().TxPipeline()
	pipe.LPush(ctx, s.requestsKey(), body)
	pipe.PExpire(ctx, s.requestsKey(), requestsKept)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis aircraft: request: %w", err)
	}
	return nil
}

// Requests is the oldest requests waiting, up to most, the oldest first. They stay
// in line until somebody takes them.
func (s *AIAircraftStore) Requests(ctx context.Context, most int) ([][]byte, error) {
	waiting, err := s.redis.Raw().LRange(ctx, s.requestsKey(), int64(-most), -1).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis aircraft: requests: %w", err)
	}
	out := make([][]byte, 0, len(waiting))
	for _, body := range slices.Backward(waiting) {
		out = append(out, []byte(body))
	}
	return out, nil
}

// TakeRequest takes one request out of the line, and reports whether it was there
// to take: two consoles that read it carry it out once. A console that dies
// carrying it out loses it, and the operator has to ask again.
func (s *AIAircraftStore) TakeRequest(ctx context.Context, body []byte) (bool, error) {
	taken, err := s.redis.Raw().LRem(ctx, s.requestsKey(), -1, body).Result()
	if err != nil {
		return false, fmt.Errorf("redis aircraft: take a request: %w", err)
	}
	return taken > 0, nil
}
