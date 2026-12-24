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

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// reserveZones takes a whole route or none of it.
//
// All-or-nothing is the point rather than an optimisation. A route taken
// halfway is an aircraft holding the first three segments of a taxi it was
// never cleared for, blocking two other aeroplanes on behalf of an instruction
// nobody ever spoke — and the controller that asked has already been told it
// could not go, so nothing is left that would give them back.
//
// Expired members are pruned as they are read. A zone whose holder died is
// somebody else's pavement the moment it lapses, and the alternative is a
// sweeper that has to run somewhere.
var reserveZones = redisgo.NewScript(`
local now = tonumber(ARGV[1])
local flight = ARGV[2]
local count = tonumber(ARGV[3])
local conflicts = {}
local merging = {}

-- A merge is two traversals of one intersection leaving by the same exit
-- from different entries: contract.SurfaceZone.Merges, which this must match.
local function merges(place, mine, theirs)
  if string.sub(place, 1, 13) ~= 'intersection:' then
    return false
  end
  local min, mout = string.match(mine, '^(.+)>(.+)$')
  local tin, tout = string.match(theirs, '^(.+)>(.+)$')
  return min ~= nil and tin ~= nil and mout == tout and min ~= tin
end

-- A diverge is two traversals of one intersection arriving by the same entry
-- and leaving by different exits: contract.SurfaceZone.Diverges. It is a
-- queue, already in its order.
local function diverges(place, mine, theirs)
  if string.sub(place, 1, 13) ~= 'intersection:' then
    return false
  end
  local min, mout = string.match(mine, '^(.+)>(.+)$')
  local tin, tout = string.match(theirs, '^(.+)>(.+)$')
  return min ~= nil and tin ~= nil and min == tin and mout ~= tout
end

for i = 1, count do
  local key = KEYS[i + 1]
  local base = 3 + (i - 1) * 4
  local place = ARGV[base + 1]
  local movement = ARGV[base + 2]
  local entries = redis.call('HGETALL', key)
  local mine = false
  local joined = {}
  for j = 1, #entries, 2 do
    local holder = entries[j]
    local stored = cjson.decode(entries[j + 1])
    if tonumber(stored['until_ms']) <= now then
      redis.call('HDEL', key, holder)
    elseif holder == flight then
      mine = true
    elseif stored['movement'] == movement then
      -- a queue
    elseif diverges(place, movement, stored['movement']) then
      -- a queue that splits
    elseif merges(place, movement, stored['movement']) then
      joined[#joined + 1] = entries[j + 1]
    else
      conflicts[#conflicts + 1] = entries[j + 1]
    end
  end
  -- Whoever held the join first goes first. A flight re-taking a join it
  -- already holds was given its order when it first took it.
  if not mine then
    for _, body in ipairs(joined) do
      merging[#merging + 1] = body
    end
  end
end

if #conflicts > 0 then
  return {0, conflicts}
end

local longest = 0
for i = 1, count do
  local key = KEYS[i + 1]
  local base = 3 + (i - 1) * 4
  local place = ARGV[base + 1]
  local body = ARGV[base + 3]
  local ttl = tonumber(ARGV[base + 4])
  redis.call('HSET', key, flight, body)
  if redis.call('PTTL', key) < ttl then
    redis.call('PEXPIRE', key, ttl)
  end
  redis.call('SADD', KEYS[1], place)
  if ttl > longest then longest = ttl end
end
if redis.call('PTTL', KEYS[1]) < longest then
  redis.call('PEXPIRE', KEYS[1], longest)
end
return {1, merging}
`)

// releaseZones is the same compare-and-set as the runway's, once per place: a
// release from a flight that no longer holds a piece of pavement must not free
// it for the flight that does.
var releaseZones = redisgo.NewScript(`
local flight = ARGV[1]
for i = 2, #KEYS do
  redis.call('HDEL', KEYS[i], flight)
  redis.call('SREM', KEYS[1], ARGV[i])
end
return 1
`)

// ZoneStore is the Redis implementation of shared surface movement authority.
//
// A place is a hash rather than a single value because most pavement is
// legitimately shared: a queue down one taxiway is several aircraft holding one
// segment with one movement, and a store that could only record one holder
// would either refuse the queue or lose everybody but the last aeroplane in it.
//
// Every member carries its own expiry inside the record, and the hash carries
// the longest of them as a backstop. That expiry is crash recovery only. A zone
// is given back when the aircraft is seen past it, because this console cannot
// know how long a taxi takes, and pavement that lapsed on a timer would be
// handed to somebody else underneath a still-moving aeroplane.
type ZoneStore struct {
	redis *Client
}

func NewZoneStore(client *Client) *ZoneStore { return &ZoneStore{redis: client} }

// zoneRecord is what a place's hash holds.
//
// The expiry is repeated as milliseconds because the pruning happens inside
// Lua, which can compare a number and cannot parse a timestamp.
type zoneRecord struct {
	UntilMillis int64                `json:"until_ms"`
	Movement    string               `json:"movement"`
	Zone        contract.SurfaceZone `json:"zone"`
}

func facilityKey(facility string) string {
	return strings.ToUpper(strings.TrimSpace(facility))
}

func (s *ZoneStore) placeKey(facility, place string) string {
	return s.redis.Key("surface-zone", facilityKey(facility)+":"+place)
}

func (s *ZoneStore) flightKey(facility, flightID string) string {
	return s.redis.Key("surface-zone-flight", facilityKey(facility)+":"+flightID)
}

func (s *ZoneStore) Reserve(ctx context.Context, zones []contract.SurfaceZone) (contract.SurfaceReservation, error) {
	if len(zones) == 0 {
		// Nothing was asked for, so nothing refused it. A route of no segments
		// is an aircraft already where it is going.
		return contract.SurfaceReservation{Granted: true}, nil
	}

	facility, flightID := zones[0].Facility, zones[0].FlightID
	now := time.Now()
	keys := []string{s.flightKey(facility, flightID)}
	argv := []any{strconv.FormatInt(now.UnixMilli(), 10), flightID, strconv.Itoa(len(zones))}

	for _, zone := range zones {
		if err := zone.Validate(); err != nil {
			return contract.SurfaceReservation{}, err
		}
		// One reservation is one aircraft's authority at one field. Mixing
		// flights or facilities into a single all-or-nothing take would make a
		// refusal for one aeroplane cancel another's route.
		if zone.FlightID != flightID || facilityKey(zone.Facility) != facilityKey(facility) {
			return contract.SurfaceReservation{}, fmt.Errorf(
				"redis surface zone: one reservation covers one flight at one facility, got %s at %s and %s at %s",
				flightID, facility, zone.FlightID, zone.Facility)
		}
		ttl := time.Until(zone.Until)
		if ttl <= 0 {
			return contract.SurfaceReservation{}, fmt.Errorf(
				"redis surface zone: %s has already expired", zone.Key())
		}
		body, err := json.Marshal(zoneRecord{
			UntilMillis: zone.Until.UnixMilli(), Movement: zone.Movement, Zone: zone,
		})
		if err != nil {
			return contract.SurfaceReservation{}, fmt.Errorf("redis surface zone: encode %s: %w", zone.Key(), err)
		}
		keys = append(keys, s.placeKey(zone.Facility, zone.Place))
		argv = append(argv, zone.Place, zone.Movement, string(body), ttl.Milliseconds())
	}

	result, err := reserveZones.Run(ctx, s.redis.Raw(), keys, argv...).Slice()
	if err != nil {
		return contract.SurfaceReservation{}, fmt.Errorf("redis surface zone: reserve for %s: %w", flightID, err)
	}
	if len(result) != 2 {
		return contract.SurfaceReservation{}, fmt.Errorf(
			"redis surface zone: reserve for %s returned %d values", flightID, len(result))
	}
	standing, _ := result[1].([]any)
	if granted, _ := result[0].(int64); granted == 1 {
		merging, err := decodeZones(standing)
		if err != nil {
			return contract.SurfaceReservation{}, err
		}
		if len(merging) == 0 {
			merging = nil
		}
		return contract.SurfaceReservation{Granted: true, Merging: merging}, nil
	}

	refused := standing
	conflicts, err := decodeZones(refused)
	if err != nil {
		return contract.SurfaceReservation{}, err
	}
	return contract.SurfaceReservation{Conflicts: conflicts}, nil
}

func (s *ZoneStore) Release(ctx context.Context, facility, flightID string, places ...string) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis surface zone: a release needs a flight")
	}
	flightKey := s.flightKey(facility, flightID)
	if len(places) == 0 {
		// Everything this flight holds. Only this flight's own controller adds
		// to its set, and the runtime serialises that flight's turns, so there
		// is nothing that could be added between reading the set and clearing
		// it.
		held, err := s.redis.Raw().SMembers(ctx, flightKey).Result()
		if err != nil && !errors.Is(err, redisgo.Nil) {
			return fmt.Errorf("redis surface zone: read what %s holds: %w", flightID, err)
		}
		places = held
	}
	if len(places) == 0 {
		return nil
	}

	keys := make([]string, 0, len(places)+1)
	keys = append(keys, flightKey)
	argv := make([]any, 0, len(places)+1)
	argv = append(argv, flightID)
	for _, place := range places {
		keys = append(keys, s.placeKey(facility, place))
		argv = append(argv, place)
	}
	if err := releaseZones.Run(ctx, s.redis.Raw(), keys, argv...).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis surface zone: release for %s: %w", flightID, err)
	}
	return nil
}

func (s *ZoneStore) Held(ctx context.Context, facility, flightID string) ([]contract.SurfaceZone, error) {
	places, err := s.redis.Raw().SMembers(ctx, s.flightKey(facility, flightID)).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis surface zone: read what %s holds: %w", flightID, err)
	}

	now := time.Now()
	var held []contract.SurfaceZone
	for _, place := range places {
		body, err := s.redis.Raw().HGet(ctx, s.placeKey(facility, place), flightID).Bytes()
		if errors.Is(err, redisgo.Nil) {
			// Released or lapsed since the set was written. The set is the
			// index rather than the authority, so the hash is believed.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("redis surface zone: read %s: %w", place, err)
		}
		var record zoneRecord
		if err := json.Unmarshal(body, &record); err != nil {
			return nil, fmt.Errorf("redis surface zone: decode %s: %w", place, err)
		}
		if record.Zone.Until.After(now) {
			held = append(held, record.Zone)
		}
	}
	return held, nil
}

func decodeZones(bodies []any) ([]contract.SurfaceZone, error) {
	zones := make([]contract.SurfaceZone, 0, len(bodies))
	for _, body := range bodies {
		var record zoneRecord
		if err := json.Unmarshal([]byte(fmt.Sprint(body)), &record); err != nil {
			return nil, fmt.Errorf("redis surface zone: decode a standing zone: %w", err)
		}
		zones = append(zones, record.Zone)
	}
	return zones, nil
}
