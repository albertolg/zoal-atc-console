package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// timerLinger bounds how long the deadlines outlive the flights they are
// about, so a console that dies leaves nothing another has to clean up by hand.
const timerLinger = 2 * time.Hour

// timerFenceLinger is how long a timer's fence outlives the last change to it.
// Shorter than a position's idle memory (positionIdleTTL), because a state that
// expired starts its versions again from one, and a fence that outlived it
// would refuse every timer the fresh state set.
const timerFenceLinger = 90 * time.Minute

// fencedTimer is the check every change to a timer makes first: a change from
// an outcome older than the last one applied to this timer is refused.
//
// Outcomes reach activation through a consumer group, so with two consoles —
// or one whose failed entry is reclaimed after the entry behind it was read —
// a flight's outcomes are applied in whatever order they are read. A readback
// reminder cancelled by the readback and then scheduled again by the outcome
// that first set it fires at a pilot who has already answered. The version is
// the controller state version the outcome committed, which only grows for a
// position; two outcomes of one version (a turn that changed nothing) are
// taken in the order they come.
const fencedTimer = `
local fence = tonumber(redis.call('HGET', KEYS[3], ARGV[2]) or '0')
local version = tonumber(ARGV[3])
if version > 0 and fence > version then
  return 0
end
if version > 0 then
  redis.call('HSET', KEYS[3], ARGV[2], ARGV[3])
  redis.call('PEXPIRE', KEYS[3], ARGV[4])
end
`

// scheduleTimer replaces a deadline rather than adding a second one. A
// controller that reschedules its readback timer means "this one, later", and a
// set that kept both would ask the pilot twice.
var scheduleTimer = redisgo.NewScript(fencedTimer + `
redis.call('ZADD', KEYS[1], ARGV[6], ARGV[1])
redis.call('HSET', KEYS[2], ARGV[1], ARGV[7])
redis.call('PEXPIRE', KEYS[1], ARGV[5])
redis.call('PEXPIRE', KEYS[2], ARGV[5])
return 1
`)

// cancelTimer is a controller taking its deadline back. The fence it leaves
// is what keeps an older outcome from setting it again.
var cancelTimer = redisgo.NewScript(fencedTimer + `
redis.call('ZREM', KEYS[1], ARGV[1])
redis.call('HDEL', KEYS[2], ARGV[1])
return 1
`)

// clearTimer takes away a deadline that has been dealt with: fired, or with
// nothing left to be about. Only the deadline that was dealt with — one the
// controller has moved since, between the firing and this, is its new
// deadline, and clearing it lost the reminder.
var clearTimer = redisgo.NewScript(`
local deadline = redis.call('ZSCORE', KEYS[1], ARGV[1])
if not deadline then
  redis.call('HDEL', KEYS[2], ARGV[1])
  return 0
end
if ARGV[2] ~= '0' and tonumber(deadline) ~= tonumber(ARGV[2]) then
  return 0
end
redis.call('ZREM', KEYS[1], ARGV[1])
redis.call('HDEL', KEYS[2], ARGV[1])
return 1
`)

// ControllerTimerStore holds the deadlines controllers set for themselves
// (activation.Timers). They are in Redis because the console that set one is
// not necessarily the one running when it comes due.
type ControllerTimerStore struct {
	redis *Client
}

func NewControllerTimerStore(client *Client) *ControllerTimerStore {
	return &ControllerTimerStore{redis: client}
}

func (s *ControllerTimerStore) deadlineKey() string { return s.redis.Key("controller-timers") }

func (s *ControllerTimerStore) kindKey() string { return s.redis.Key("controller-timer-kinds") }

func (s *ControllerTimerStore) fenceKey(timer activation.Timer) string {
	return s.redis.Key("controller-timer-fence", string(timer.Role), timer.FlightID)
}

// timerRecord is what a member carries beyond its identity: the kind the
// controller named it with, and the deadline it is waiting on.
type timerRecord struct {
	Kind     string `json:"kind"`
	Deadline int64  `json:"deadline_ms"`
	// ArmedAtTurn is how many transmissions the aircraft had made when the
	// timer was set. Dropped here, every timer came back armed at zero, and
	// "has the pilot spoken since?" was true of any pilot who had ever spoken:
	// out of LaGuardia on 24 October Delivery's readback reminder fired nine
	// times in four minutes and was silenced as "already answering" every
	// time.
	ArmedAtTurn uint64 `json:"armed_at_turn,omitempty"`
	// Station and Facility are the position that set the timer, where it
	// fires. Dropped here like ArmedAtTurn once was, every timer came back
	// from Redis naming no position and fired wherever custody was by then,
	// at a position whose memory had never set it.
	Station  string `json:"station,omitempty"`
	Facility string `json:"facility,omitempty"`
}

func (s *ControllerTimerStore) Schedule(ctx context.Context, timer activation.Timer) error {
	if err := timer.Validate(); err != nil {
		return err
	}
	if timer.Deadline.IsZero() {
		return fmt.Errorf("redis controller timer: timer %s has no deadline", timer.ID)
	}
	body, err := json.Marshal(timerRecord{
		Kind: timer.Kind, Deadline: timer.Deadline.UnixMilli(), ArmedAtTurn: timer.ArmedAtTurn,
		Station: timer.Station, Facility: timer.Facility,
	})
	if err != nil {
		return fmt.Errorf("redis controller timer: encode timer: %w", err)
	}
	err = scheduleTimer.Run(ctx, s.redis.Raw(),
		[]string{s.deadlineKey(), s.kindKey(), s.fenceKey(timer)},
		timer.Key(), timer.Station+"\x1f"+timer.ID, timer.Version, timerFenceLinger.Milliseconds(),
		timerLinger.Milliseconds(), timer.Deadline.UnixMilli(), string(body)).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis controller timer: schedule %s: %w", timer.ID, err)
	}
	return nil
}

func (s *ControllerTimerStore) Cancel(ctx context.Context, timer activation.Timer) error {
	if err := timer.Validate(); err != nil {
		return err
	}
	err := cancelTimer.Run(ctx, s.redis.Raw(),
		[]string{s.deadlineKey(), s.kindKey(), s.fenceKey(timer)},
		timer.Key(), timer.Station+"\x1f"+timer.ID, timer.Version, timerFenceLinger.Milliseconds()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis controller timer: cancel %s: %w", timer.ID, err)
	}
	return nil
}

func (s *ControllerTimerStore) Clear(ctx context.Context, timer activation.Timer) error {
	if err := timer.Validate(); err != nil {
		return err
	}
	var deadline int64
	if !timer.Deadline.IsZero() {
		deadline = timer.Deadline.UnixMilli()
	}
	err := clearTimer.Run(ctx, s.redis.Raw(),
		[]string{s.deadlineKey(), s.kindKey()}, timer.Key(), deadline).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis controller timer: clear %s: %w", timer.ID, err)
	}
	return nil
}

// Due is every deadline that has passed, left in place until whoever fires it
// says it is done.
func (s *ControllerTimerStore) Due(ctx context.Context, now time.Time, limit int64) ([]activation.Timer, error) {
	if limit <= 0 {
		limit = 32
	}
	members, err := s.redis.Raw().ZRangeArgs(ctx, redisgo.ZRangeArgs{
		Key: s.deadlineKey(), ByScore: true,
		Start: "-inf", Stop: fmt.Sprint(now.UnixMilli()), Count: limit,
	}).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis controller timer: due timers: %w", err)
	}
	if len(members) == 0 {
		return nil, nil
	}
	kinds, err := s.redis.Raw().HMGet(ctx, s.kindKey(), members...).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis controller timer: timer kinds: %w", err)
	}
	timers := make([]activation.Timer, 0, len(members))
	for index, member := range members {
		timer, ok := timerFromKey(member)
		if !ok {
			continue
		}
		if index < len(kinds) {
			if raw, isString := kinds[index].(string); isString {
				var record timerRecord
				if json.Unmarshal([]byte(raw), &record) == nil {
					timer.Kind = record.Kind
					timer.Deadline = time.UnixMilli(record.Deadline).UTC()
					timer.ArmedAtTurn = record.ArmedAtTurn
					timer.Station = record.Station
					timer.Facility = record.Facility
				}
			}
		}
		timers = append(timers, timer)
	}
	return timers, nil
}

// timerFromKey reads back the identity a timer was stored under.
func timerFromKey(member string) (activation.Timer, bool) {
	parts := strings.Split(member, "\x1f")
	if len(parts) != 3 {
		return activation.Timer{}, false
	}
	role := contract.Role(parts[0])
	if role.Validate() != nil {
		return activation.Timer{}, false
	}
	return activation.Timer{Role: role, FlightID: parts[1], ID: parts[2]}, true
}
