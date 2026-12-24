package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// custodyLinger bounds how long the record outlives the flight it is about, so
// a console that dies leaves nothing another has to clean up by hand.
const custodyLinger = 2 * time.Hour

// awaitingLinger bounds how long an unanswered instruction claims the pilot's
// next call on a shared channel. A readback comes within seconds; a pilot who
// never gave one and calls two minutes later is making a new call.
const awaitingLinger = 2 * time.Minute

// CustodyStore is the record of who has an aircraft (activation.Interest and
// routing.Handoffs): which controllers have worked it and from which position,
// where the last handoff sent it, and which of them is waiting for a readback.
//
// It is in Redis because the console that watched a controller work an
// aircraft is not necessarily the one that sees the aircraft move.
type CustodyStore struct {
	redis *Client
}

func NewCustodyStore(client *Client) *CustodyStore { return &CustodyStore{redis: client} }

func (s *CustodyStore) interestKey(flightID string) string {
	return s.redis.Key("controller-interest", flightID)
}

// facilityKey is where each interested role was last working this flight from.
//
// A second key rather than a field on the first, because the first is a set and
// has been one in every running console. Repurposing it would make a rolling
// deploy answer WRONGTYPE for every flight already in the air, and the record
// of who is interested is the one thing that must not go missing while an
// aircraft is being worked.
func (s *CustodyStore) facilityKey(flightID string) string {
	return s.redis.Key("controller-facility", flightID)
}

// stationKey is the position each interested role last worked this flight
// from: who has the aircraft, rather than which airport it is near.
func (s *CustodyStore) stationKey(flightID string) string {
	return s.redis.Key("controller-station", flightID)
}

func (s *CustodyStore) handedKey(flightID string) string {
	return s.redis.Key("controller-handed", flightID)
}

func (s *CustodyStore) handedStationKey(flightID string) string {
	return s.redis.Key("controller-handed-station", flightID)
}

func (s *CustodyStore) handedChannelKey(flightID string) string {
	return s.redis.Key("controller-handed-channel", flightID)
}

func (s *CustodyStore) handedAtKey(flightID string) string {
	return s.redis.Key("controller-handed-at", flightID)
}

func (s *CustodyStore) awaitingKey(flightID string) string {
	return s.redis.Key("controller-awaiting-readback", flightID)
}

// Note records that a controller has worked this flight.
func (s *CustodyStore) Note(ctx context.Context, flightID string, role contract.Role, facility, stationID string) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis custody: interest needs a flight")
	}
	if err := role.Validate(); err != nil {
		return err
	}
	pipe := s.redis.Raw().Pipeline()
	pipe.SAdd(ctx, s.interestKey(flightID), string(role))
	pipe.PExpire(ctx, s.interestKey(flightID), custodyLinger)
	if facility = strings.TrimSpace(facility); facility != "" {
		// Only when there is one. A role that acted with no station behind it
		// has not moved, and overwriting the last known field with nothing
		// would lose the aircraft the moment anything odd happened.
		pipe.HSet(ctx, s.facilityKey(flightID), string(role), facility)
		pipe.PExpire(ctx, s.facilityKey(flightID), custodyLinger)
	}
	if stationID = strings.TrimSpace(stationID); stationID != "" {
		pipe.HSet(ctx, s.stationKey(flightID), string(role), stationID)
		pipe.PExpire(ctx, s.stationKey(flightID), custodyLinger)
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis custody: note %s for %s: %w", role, flightID, err)
	}
	return nil
}

// Roles is every controller that has worked this flight, in the order of the
// control chain so what a console does with them is stable.
func (s *CustodyStore) Roles(ctx context.Context, flightID string) ([]contract.Role, error) {
	members, err := s.redis.Raw().SMembers(ctx, s.interestKey(flightID)).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis custody: interested roles for %s: %w", flightID, err)
	}
	held := map[contract.Role]bool{}
	for _, member := range members {
		role := contract.Role(member)
		if role.Validate() == nil {
			held[role] = true
		}
	}
	var roles []contract.Role
	for _, role := range contract.Roles {
		if held[role] {
			roles = append(roles, role)
		}
	}
	return roles, nil
}

// Facility is the field this role was last working this flight from.
func (s *CustodyStore) Facility(ctx context.Context, flightID string, role contract.Role) (string, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", false, errors.New("redis custody: a facility needs a flight")
	}
	if err := role.Validate(); err != nil {
		return "", false, err
	}
	facility, err := s.redis.Raw().HGet(ctx, s.facilityKey(flightID), string(role)).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis custody: facility for %s %s: %w", role, flightID, err)
	}
	facility = strings.TrimSpace(facility)
	return facility, facility != "", nil
}

// Station is the position this role last worked this flight from.
func (s *CustodyStore) Station(ctx context.Context, flightID string, role contract.Role) (string, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", false, nil
	}
	station, err := s.redis.Raw().HGet(ctx, s.stationKey(flightID), string(role)).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis custody: station for %s %s: %w", role, flightID, err)
	}
	station = strings.TrimSpace(station)
	return station, station != "", nil
}

// WorkedStations is every position a controller has worked this flight from,
// in the order of the control chain.
func (s *CustodyStore) WorkedStations(ctx context.Context, flightID string) ([]string, error) {
	if strings.TrimSpace(flightID) == "" {
		return nil, nil
	}
	byRole, err := s.redis.Raw().HGetAll(ctx, s.stationKey(flightID)).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis custody: worked stations for %s: %w", flightID, err)
	}
	var stations []string
	for _, role := range contract.Roles {
		if station := strings.TrimSpace(byRole[string(role)]); station != "" {
			stations = append(stations, station)
		}
	}
	return stations, nil
}

// Forget drops who has been working this flight: the pilot has said the
// journey is over, and the next one starts with nobody holding it.
func (s *CustodyStore) Forget(ctx context.Context, flightID string) error {
	if strings.TrimSpace(flightID) == "" {
		return nil
	}
	if err := s.redis.Raw().Del(ctx, s.stationKey(flightID), s.facilityKey(flightID),
		s.handedKey(flightID), s.handedStationKey(flightID), s.handedChannelKey(flightID),
		s.awaitingKey(flightID)).Err(); err != nil {
		return fmt.Errorf("redis custody: forget %s: %w", flightID, err)
	}
	return nil
}

// handFlight records a handoff unless a later-decided one is already
// recorded. The fence outlives Forget, so a handoff from before the pilot
// pressed "new flight", read late, cannot land on the new flight.
var handFlight = redisgo.NewScript(`
local at = tonumber(ARGV[3])
if at > 0 and tonumber(redis.call('GET', KEYS[4]) or '0') > at then
  return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[4])
if ARGV[2] ~= '' then
  redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[4])
else
  -- A handoff naming nobody replaces one that did: the pilot is not on
  -- their way to the old position any more.
  redis.call('DEL', KEYS[2])
end
if ARGV[5] ~= '0' then
  redis.call('SET', KEYS[3], ARGV[5], 'PX', ARGV[4])
else
  redis.call('DEL', KEYS[3])
end
if at > 0 then
  redis.call('SET', KEYS[4], ARGV[3], 'PX', ARGV[4])
end
return 1
`)

// Handed records the new position and channel in one step, so routing
// cannot combine one handoff's position with another's channel, unless a
// handoff decided later is already recorded.
func (s *CustodyStore) Handed(ctx context.Context, flightID string, role contract.Role, stationID string, channel contract.FrequencyHz, at time.Time) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis custody: a handoff needs a flight")
	}
	if err := role.Validate(); err != nil {
		return err
	}
	var decided int64
	if !at.IsZero() {
		decided = at.UnixMilli()
	}
	err := handFlight.Run(ctx, s.redis.Raw(),
		[]string{s.handedKey(flightID), s.handedStationKey(flightID), s.handedChannelKey(flightID), s.handedAtKey(flightID)},
		string(role), strings.TrimSpace(stationID), decided, custodyLinger.Milliseconds(),
		strconv.FormatUint(uint64(channel), 10)).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis custody: handed %s to %s: %w", flightID, role, err)
	}
	return nil
}

// HandedContact is the latest handoff's position and channel from one read.
func (s *CustodyStore) HandedContact(ctx context.Context, flightID string) (string, contract.FrequencyHz, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", 0, nil
	}
	values, err := s.redis.Raw().MGet(ctx, s.handedStationKey(flightID), s.handedChannelKey(flightID)).Result()
	if err != nil {
		return "", 0, fmt.Errorf("redis custody: handed contact for %s: %w", flightID, err)
	}
	station, _ := values[0].(string)
	frequency, _ := values[1].(string)
	channel, _ := strconv.ParseUint(frequency, 10, 64)
	return strings.TrimSpace(station), contract.FrequencyHz(channel), nil
}

// HandedStation is the position this flight was last told to contact, if the
// last handoff named one.
func (s *CustodyStore) HandedStation(ctx context.Context, flightID string) (string, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", false, nil
	}
	value, err := s.redis.Raw().Get(ctx, s.handedStationKey(flightID)).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis custody: handed station for %s: %w", flightID, err)
	}
	value = strings.TrimSpace(value)
	return value, value != "", nil
}

// HandedChannel is the channel the last handoff named, if it named one.
func (s *CustodyStore) HandedChannel(ctx context.Context, flightID string) (contract.FrequencyHz, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return 0, false, nil
	}
	value, err := s.redis.Raw().Get(ctx, s.handedChannelKey(flightID)).Int64()
	if errors.Is(err, redisgo.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("redis custody: handed channel for %s: %w", flightID, err)
	}
	return contract.FrequencyHz(value), value > 0, nil
}

// HandedTo is the role this flight was last handed to, if any controller has
// handed it anywhere lately.
func (s *CustodyStore) HandedTo(ctx context.Context, flightID string) (contract.Role, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", false, nil
	}
	value, err := s.redis.Raw().Get(ctx, s.handedKey(flightID)).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis custody: handed role for %s: %w", flightID, err)
	}
	role := contract.Role(strings.TrimSpace(value))
	if role.Validate() != nil {
		return "", false, nil
	}
	return role, true, nil
}

// Awaiting records that this role said an instruction on this channel and is
// waiting for the readback.
func (s *CustodyStore) Awaiting(ctx context.Context, flightID string, role contract.Role, channel contract.FrequencyHz) error {
	if strings.TrimSpace(flightID) == "" || channel <= 0 {
		return nil
	}
	if err := role.Validate(); err != nil {
		return err
	}
	value := fmt.Sprintf("%s|%d", role, int64(channel))
	if err := s.redis.Raw().Set(ctx, s.awaitingKey(flightID), value, awaitingLinger).Err(); err != nil {
		return fmt.Errorf("redis custody: awaiting %s for %s: %w", role, flightID, err)
	}
	return nil
}

// Answered clears the wait, where it is this role's: the pilot has spoken to
// it since. Another role's wait is left alone.
func (s *CustodyStore) Answered(ctx context.Context, flightID string, role contract.Role) error {
	current, _, waiting, err := s.AwaitingReply(ctx, flightID)
	if err != nil || !waiting || current != role {
		return err
	}
	return s.redis.Raw().Del(ctx, s.awaitingKey(flightID)).Err()
}

// AwaitingReply is the role waiting for this flight's readback and the channel
// it said the instruction on.
func (s *CustodyStore) AwaitingReply(ctx context.Context, flightID string) (contract.Role, contract.FrequencyHz, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", 0, false, nil
	}
	value, err := s.redis.Raw().Get(ctx, s.awaitingKey(flightID)).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, fmt.Errorf("redis custody: awaiting readback for %s: %w", flightID, err)
	}
	roleText, channelText, ok := strings.Cut(value, "|")
	channel, convErr := strconv.ParseInt(channelText, 10, 64)
	role := contract.Role(roleText)
	if !ok || convErr != nil || channel <= 0 || role.Validate() != nil {
		return "", 0, false, nil
	}
	return role, contract.FrequencyHz(channel), true, nil
}
