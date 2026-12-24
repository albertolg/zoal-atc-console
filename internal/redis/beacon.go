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

// assignCode is compare-and-set on the flight holding a code, then a probe for
// a free one.
//
// The holder gets its own code back and both leases are refreshed, which is
// what makes a reissued clearance, a corrected readback and a recovered turn
// safe: all three ask again, and all three must get the code the pilot already
// wrote down rather than a second one.
//
// The probe walks forward from the preferred code. Starting somewhere different
// for each flight is what keeps two consoles clearing two aircraft at the same
// moment from contending on the same first candidate, and honouring a free
// preference is what keeps a flight on a stable code across a restart.
//
// Keys are built inside the script rather than declared, which this needs to be
// able to probe at all and which ties it to a single-node Redis. That is what
// the rest of this package already assumes.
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

// releaseCode is the same compare-and-set in reverse: a release from a flight
// that no longer holds the code must not free it for the flight that does.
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
	// It is a lease for the same reason a runway hold is: a console killed
	// between assigning a code and releasing it never gets to give it back, and
	// a pool nothing can return to is a facility that stops issuing clearances.
	//
	// Long, because nothing refreshes it after Delivery hands the aircraft on,
	// and a code given back while the aircraft is still squawking it can be
	// issued to a second aircraft on the same screen. Twelve hours was shorter
	// than a long-haul flight; this is the controller state's bound, the same as
	// the strip's, so the code lasts as long as the clearance that assigned it.
	// The explicit releases — a cancellation, a clearance the aircraft never
	// received, a flight session that ended — are what actually return codes in
	// the ordinary case. The lease is only the backstop for the console that
	// died.
	codeLife = controllerStateTTL
	// codeProbes bounds the walk for a free code. The pool is 4,096 wide and
	// the walk starts somewhere different for every flight, so reaching even a
	// fraction of this means the facility is close to full; going the whole way
	// round would spend the time to prove it on every allocation.
	codeProbes = 512
)

// BeaconStore is the Redis implementation of the transponder-code pool.
//
// Two keys per assignment, both leased: the code says which flight holds it and
// the flight says which code it holds. Both are needed. One answers "is this
// code free", which is the question the pool exists for; the other answers
// "what does this aircraft already have", which is what makes asking twice safe.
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
		// Every code the probe reached is held. A facility with nothing left to
		// assign is a real state, and it is not an error.
		return "", false, nil
	}
	return code, true, nil
}

func (s *BeaconStore) Release(ctx context.Context, flightID, code string) error {
	if strings.TrimSpace(flightID) == "" || strings.TrimSpace(code) == "" {
		// A release naming neither the flight nor the code would free whatever
		// happened to be there, including a code somebody else now holds.
		return errors.New("redis beacon: release needs a flight and a code")
	}
	err := releaseCode.Run(ctx, s.redis.Raw(), []string{s.prefix()},
		s.prefix(), flightID, code).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis beacon: release %s: %w", code, err)
	}
	return nil
}

// HeldBy is who holds a code, for the operational surfaces that ask. It is not
// part of the controller port: a controller has no business enumerating the
// pool.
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

// Held is the code a flight holds, for the console's own aircraft, whose
// session can be ended by a console that never saw the code they were given
// (the sweep of a flight whose console died). A code another flight now holds
// is not this one's.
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
