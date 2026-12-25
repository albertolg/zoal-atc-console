package redis

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// assignCode returns the code a flight already holds, or probes for a free one.
//
// The holder gets its own code back with both leases refreshed, so a reissued
// clearance, a corrected readback and a recovered turn all see the code the
// pilot already wrote down.
//
// The probe walks forward from the preferred code. A different starting point
// per flight keeps concurrent allocations from contending on the same
// candidate, and honouring a free preference keeps a flight on a stable code
// across a restart.
//
// Keys are built inside the script, which the probe needs, and which ties it to
// a single-node Redis.
var assignCode = redisgo.NewScript(`
local prefix = ARGV[1]
local flight = ARGV[2]
local start  = tonumber(ARGV[3])
local ttl    = tonumber(ARGV[4])
local probes = tonumber(ARGV[5])
local reserved = {}
for word in string.gmatch(ARGV[6], '[^,]+') do reserved[word] = true end

local flightKey = prefix .. 'flight:' .. flight
local held = redis.call('GET', flightKey)
if held then
  local owner = redis.call('GET', prefix .. 'code:' .. held)
  if owner == flight then
    redis.call('PEXPIRE', flightKey, ttl)
    redis.call('PEXPIRE', prefix .. 'code:' .. held, ttl)
    return held
  end
end

for step = 0, probes - 1 do
  local value = (start + step) % 4096
  local code = string.format('%04o', value)
  if not reserved[code] then
    local codeKey = prefix .. 'code:' .. code
    if redis.call('SET', codeKey, flight, 'PX', ttl, 'NX') then
      redis.call('SET', flightKey, code, 'PX', ttl)
      return code
    end
  end
end
return ''
`)

// releaseCode frees a code only while the flight still holds it, so a late
// release cannot free it for the flight that has it now.
var releaseCode = redisgo.NewScript(`
local prefix = ARGV[1]
local flight = ARGV[2]
local code   = ARGV[3]
local codeKey = prefix .. 'code:' .. code
if redis.call('GET', codeKey) == flight then
  redis.call('DEL', codeKey)
end
local flightKey = prefix .. 'flight:' .. flight
if redis.call('GET', flightKey) == code then
  redis.call('DEL', flightKey)
end
return 1
`)

const (
	// codeLife is how long a flight keeps a code without asking again.
	//
	// It is a lease so that a console killed between assigning a code and
	// releasing it does not leak the code from the pool.
	//
	// It matches the controller state's lifetime because nothing refreshes it
	// after Delivery hands the aircraft on, and a code that lapsed while the
	// aircraft was still squawking it could be issued to a second aircraft.
	// Codes are normally returned by an explicit release: a cancellation, an
	// undelivered clearance, or the end of the flight session.
	codeLife = controllerStateTTL
	// codeProbes bounds the walk for a free code. The pool is 4,096 wide and
	// each flight starts somewhere different, so exhausting this many probes
	// means the facility is close to full, and walking the whole pool on every
	// allocation would only prove it slowly.
	codeProbes = 512
)

// BeaconStore is the Redis implementation of the transponder-code pool.
//
// Each assignment has two leased keys. Code to flight answers whether a code is
// free; flight to code answers what an aircraft already has, which makes asking
// twice safe.
type BeaconStore struct {
	redis *Client
}

func NewBeaconStore(client *Client) *BeaconStore { return &BeaconStore{redis: client} }

// prefix is the namespace both key families share, so the script can build
// either from one argument.
func (s *BeaconStore) prefix() string { return s.redis.Key("beacon") + ":" }

// reserved is the list the script steps over, in the form it parses.
func reserved() string {
	codes := make([]string, 0, len(contract.ReservedCodes))
	for code := range contract.ReservedCodes {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return strings.Join(codes, ",")
}

func (s *BeaconStore) Assign(ctx context.Context, flightID, preferred string) (string, bool, error) {
	if strings.TrimSpace(flightID) == "" {
		return "", false, errors.New("redis beacon: assign needs a flight")
	}
	start := 0
	if value, err := strconv.ParseInt(strings.TrimSpace(preferred), 8, 32); err == nil &&
		len(strings.TrimSpace(preferred)) == 4 {
		start = int(value)
	}
	code, err := assignCode.Run(ctx, s.redis.Raw(), []string{s.prefix()},
		s.prefix(), flightID, start, codeLife.Milliseconds(), codeProbes, reserved()).Text()
	if err != nil {
		return "", false, fmt.Errorf("redis beacon: assign for %s: %w", flightID, err)
	}
	if code == "" {
		// Every code the probe reached is held. A full pool is not an error.
		return "", false, nil
	}
	return code, true, nil
}

func (s *BeaconStore) Release(ctx context.Context, flightID, code string) error {
	if strings.TrimSpace(flightID) == "" || strings.TrimSpace(code) == "" {
		// A release naming no flight or no code could free a code somebody else
		// now holds.
		return errors.New("redis beacon: release needs a flight and a code")
	}
	err := releaseCode.Run(ctx, s.redis.Raw(), []string{s.prefix()},
		s.prefix(), flightID, code).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis beacon: release %s: %w", code, err)
	}
	return nil
}

// HeldBy is who holds a code, for operational surfaces. It is not part of the
// controller port, because no controller needs to enumerate the pool.
func (s *BeaconStore) HeldBy(ctx context.Context, code string) (string, bool, error) {
	flight, err := s.redis.Raw().Get(ctx, s.prefix()+"code:"+code).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis beacon: read holder of %s: %w", code, err)
	}
	return flight, true, nil
}

// Held is the code a flight holds. It lets a console end the session of an AI
// aircraft whose code another console assigned. A code another flight now holds
// is not reported.
func (s *BeaconStore) Held(ctx context.Context, flightID string) (string, bool, error) {
	code, err := s.redis.Raw().Get(ctx, s.prefix()+"flight:"+flightID).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis beacon: read code of %s: %w", flightID, err)
	}
	holder, held, err := s.HeldBy(ctx, code)
	if err != nil || !held || holder != flightID {
		return "", false, err
	}
	return code, true, nil
}
