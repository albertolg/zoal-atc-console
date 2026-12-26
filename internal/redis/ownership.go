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

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

const (
	// DefaultLeaseTTL is how long ownership survives without a heartbeat: long
	// enough to ride out a slow moment, short enough that the flights of a
	// console which died are released while their clients are still redialling.
	DefaultLeaseTTL = 15 * time.Second
	// epochTTL must outlive any lease by a wide margin. If the counter expired
	// while a flight was away, epochs would restart at one and a transmission
	// fenced to an old connection could match a new one.
	epochTTL = 24 * time.Hour
)

// claimFlight takes ownership only if nobody holds it, and stamps the claim
// with a fresh epoch. Both keys share a hash tag so the script stays in one
// cluster slot, and an epoch is only spent on a claim that succeeds.
var claimFlight = redisgo.NewScript(`
local holder = redis.call('GET', KEYS[1])
if holder then
  return {0, holder}
end
local epoch = redis.call('INCR', KEYS[2])
redis.call('PEXPIRE', KEYS[2], ARGV[3])
redis.call('SET', KEYS[1], ARGV[1] .. ':' .. epoch, 'PX', ARGV[2])
return {1, tostring(epoch)}
`)

// renewFlight is compare-and-set, as is giving the lease up (dropIfHolder):
// only the console and epoch that took a lease may refresh or release it.
var renewFlight = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return 0
`)

// supersedeFlight takes a flight from one particular lease: only while that is
// still the lease, with a fresh epoch, and forgetting when the old holder last
// heard its aircraft. All three keys share the flight's hash tag.
var supersedeFlight = redisgo.NewScript(`
local holder = redis.call('GET', KEYS[1])
if holder ~= ARGV[1] then
  return {0, holder or ''}
end
local epoch = redis.call('INCR', KEYS[2])
redis.call('PEXPIRE', KEYS[2], ARGV[4])
redis.call('SET', KEYS[1], ARGV[2] .. ':' .. epoch, 'PX', ARGV[3])
redis.call('DEL', KEYS[3])
return {1, tostring(epoch)}
`)

// OwnershipStore fences each flight's socket to one console instance.
//
// Ownership is a lease rather than a stored flag because an instance killed
// outright never clears a flag, and its flights would show as connected to a
// console that no longer exists.
type OwnershipStore struct {
	redis   *Client
	console string
	ttl     time.Duration
}

func NewOwnershipStore(client *Client, console string, ttl time.Duration) (*OwnershipStore, error) {
	if client == nil {
		return nil, errors.New("redis ownership: client is required")
	}
	if strings.TrimSpace(console) == "" {
		return nil, errors.New("redis ownership: console instance identifier is required")
	}
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	return &OwnershipStore{redis: client, console: console, ttl: ttl}, nil
}

// TTL is how long a lease survives without a heartbeat.
func (s *OwnershipStore) TTL() time.Duration { return s.ttl }

func (s *OwnershipStore) tag(flightID string) string {
	sum := sha256.Sum256([]byte(flightID))
	return "{" + hex.EncodeToString(sum[:]) + "}"
}

func (s *OwnershipStore) leaseKey(flightID string) string {
	return s.redis.Key("flight-lease", s.tag(flightID))
}

func (s *OwnershipStore) epochKey(flightID string) string {
	return s.redis.Key("flight-epoch", s.tag(flightID))
}

func (s *OwnershipStore) heardKey(flightID string) string {
	return s.redis.Key("flight-heard", s.tag(flightID))
}

func (s *OwnershipStore) value(epoch uint64) string {
	return held(s.console, epoch)
}

// held is a lease as the lease key stores it.
func held(console string, epoch uint64) string {
	return console + ":" + strconv.FormatUint(epoch, 10)
}

// Claim takes exclusive ownership of one flight, or reports that somebody else
// has it.
func (s *OwnershipStore) Claim(ctx context.Context, flightID string) (gateway.Lease, error) {
	if strings.TrimSpace(flightID) == "" {
		return gateway.Lease{}, errors.New("redis ownership: flight is required")
	}
	result, err := claimFlight.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(flightID), s.epochKey(flightID)},
		s.console, s.ttl.Milliseconds(), epochTTL.Milliseconds(),
	).Slice()
	if err != nil {
		return gateway.Lease{}, fmt.Errorf("redis ownership: claim %s: %w", flightID, err)
	}
	if len(result) != 2 {
		return gateway.Lease{}, fmt.Errorf("redis ownership: claim %s returned %d values", flightID, len(result))
	}
	taken, _ := result[0].(int64)
	detail := fmt.Sprint(result[1])
	if taken != 1 {
		holder, _, _ := strings.Cut(detail, ":")
		return gateway.Lease{}, fmt.Errorf("%w: held by %s", gateway.ErrFlightOwned, holder)
	}
	epoch, err := strconv.ParseUint(detail, 10, 64)
	if err != nil {
		return gateway.Lease{}, fmt.Errorf("redis ownership: claim %s returned epoch %q: %w", flightID, detail, err)
	}
	return gateway.Lease{FlightID: flightID, Epoch: epoch, Console: s.console}, nil
}

// Renew refreshes every lease this instance holds and reports the ones it has
// lost.
//
// A lost lease is not an error: another console legitimately took the flight
// over. The caller must act on it at once, because it holds a socket it is no
// longer allowed to write to.
func (s *OwnershipStore) Renew(ctx context.Context, leases ...gateway.Lease) ([]gateway.Lease, error) {
	if len(leases) == 0 {
		// Ping even with no leases: the gateway judges Redis's health from this
		// call, and must not report health it has not seen.
		if err := s.redis.Raw().Ping(ctx).Err(); err != nil {
			return nil, fmt.Errorf("redis ownership: %w", err)
		}
		return nil, nil
	}

	lost, err := s.renewOnce(ctx, leases)
	if err == nil || !strings.Contains(err.Error(), "NOSCRIPT") {
		return lost, err
	}
	// A pipelined script cannot fall back from EVALSHA to EVAL on its own,
	// because no error is seen until the whole pipeline executes. Redis forgets
	// its script cache on restart and on SCRIPT FLUSH, so this can happen at
	// any time.
	if loadErr := renewFlight.Load(ctx, s.redis.Raw()).Err(); loadErr != nil {
		return nil, fmt.Errorf("redis ownership: load renew script: %w", loadErr)
	}
	return s.renewOnce(ctx, leases)
}

func (s *OwnershipStore) renewOnce(ctx context.Context, leases []gateway.Lease) ([]gateway.Lease, error) {
	pipe := s.redis.Raw().Pipeline()
	results := make([]*redisgo.Cmd, len(leases))
	for i, lease := range leases {
		results[i] = renewFlight.Run(ctx, pipe,
			[]string{s.leaseKey(lease.FlightID)}, s.value(lease.Epoch), s.ttl.Milliseconds())
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis ownership: renew %d leases: %w", len(leases), err)
	}

	var lost []gateway.Lease
	for i, cmd := range results {
		refreshed, err := cmd.Int64()
		if err != nil && !errors.Is(err, redisgo.Nil) {
			return nil, fmt.Errorf("redis ownership: renew %s: %w", leases[i].FlightID, err)
		}
		if refreshed != 1 {
			lost = append(lost, leases[i])
		}
	}
	return lost, nil
}

// Release gives up a lease, so a rolling restart hands the flight over at once
// rather than after the lease TTL.
func (s *OwnershipStore) Release(ctx context.Context, lease gateway.Lease) error {
	if err := dropIfHolder.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(lease.FlightID)}, s.value(lease.Epoch)).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis ownership: release %s: %w", lease.FlightID, err)
	}
	return nil
}

// Holder reports which console holds a flight, and at what epoch. Components
// other than the gateway use it to tell whether and where a pilot is connected.
func (s *OwnershipStore) Holder(ctx context.Context, flightID string) (console string, epoch uint64, held bool) {
	value, err := s.redis.Raw().Get(ctx, s.leaseKey(flightID)).Result()
	if err != nil {
		return "", 0, false
	}
	console, epoch = holderOf(value)
	return console, epoch, true
}

// Holders is Holder for many flights in one round trip. A flight nobody holds
// is left out.
func (s *OwnershipStore) Holders(ctx context.Context, flightIDs []string) (map[string]flight.Holding, error) {
	pipe := s.redis.Raw().Pipeline()
	leases := make([]*redisgo.StringCmd, len(flightIDs))
	for i, id := range flightIDs {
		leases[i] = pipe.Get(ctx, s.leaseKey(id))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis ownership: holders of %d flights: %w", len(flightIDs), err)
	}
	holders := make(map[string]flight.Holding, len(flightIDs))
	for i, id := range flightIDs {
		if value, err := leases[i].Result(); err == nil {
			console, epoch := holderOf(value)
			holders[id] = flight.Holding{Console: console, Epoch: epoch}
		}
	}
	return holders, nil
}

// holderOf reads a lease as held writes it. An epoch that cannot be read is
// zero.
func holderOf(value string) (console string, epoch uint64) {
	console, rest, _ := strings.Cut(value, ":")
	epoch, err := strconv.ParseUint(rest, 10, 64)
	if err != nil {
		return console, 0
	}
	return console, epoch
}

// RecordHeard stores when this console last heard each flight's aircraft, under
// the lease it holds the flight by, for other consoles to read
// (gateway.Handover). It lives as long as a lease does without renewal.
func (s *OwnershipStore) RecordHeard(ctx context.Context, heard ...gateway.Heard) error {
	if len(heard) == 0 {
		return nil
	}
	pipe := s.redis.Raw().Pipeline()
	for _, h := range heard {
		pipe.Set(ctx, s.heardKey(h.Lease.FlightID),
			held(h.Lease.Console, h.Lease.Epoch)+":"+strconv.FormatInt(h.At.UnixMilli(), 10), s.ttl)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis ownership: record heard for %d flights: %w", len(heard), err)
	}
	return nil
}

// LastHeard is a flight's lease and when its holder last heard the aircraft. It
// is unknown when the flight is not held, or when its holder has recorded
// nothing under its current lease.
func (s *OwnershipStore) LastHeard(ctx context.Context, flightID string) (gateway.Heard, bool, error) {
	values, err := s.redis.Raw().MGet(ctx, s.leaseKey(flightID), s.heardKey(flightID)).Result()
	if err != nil {
		return gateway.Heard{}, false, fmt.Errorf("redis ownership: last heard %s: %w", flightID, err)
	}
	lease, _ := values[0].(string)
	heard, _ := values[1].(string)
	if lease == "" || !strings.HasPrefix(heard, lease+":") {
		return gateway.Heard{}, false, nil
	}
	console, epochText, _ := strings.Cut(lease, ":")
	epoch, err := strconv.ParseUint(epochText, 10, 64)
	if err != nil {
		return gateway.Heard{}, false, nil
	}
	millis, err := strconv.ParseInt(strings.TrimPrefix(heard, lease+":"), 10, 64)
	if err != nil {
		return gateway.Heard{}, false, nil
	}
	return gateway.Heard{
		Lease: gateway.Lease{FlightID: flightID, Epoch: epoch, Console: console},
		At:    time.UnixMilli(millis),
	}, true, nil
}

// Supersede takes a flight from the holder of silent, while silent is still
// its lease, with a fresh epoch. The old holder learns at its next renewal.
func (s *OwnershipStore) Supersede(ctx context.Context, silent gateway.Lease) (gateway.Lease, error) {
	result, err := supersedeFlight.Run(ctx, s.redis.Raw(),
		[]string{s.leaseKey(silent.FlightID), s.epochKey(silent.FlightID), s.heardKey(silent.FlightID)},
		held(silent.Console, silent.Epoch), s.console, s.ttl.Milliseconds(), epochTTL.Milliseconds(),
	).Slice()
	if err != nil {
		return gateway.Lease{}, fmt.Errorf("redis ownership: supersede %s: %w", silent.FlightID, err)
	}
	if len(result) != 2 {
		return gateway.Lease{}, fmt.Errorf("redis ownership: supersede %s returned %d values", silent.FlightID, len(result))
	}
	if taken, _ := result[0].(int64); taken != 1 {
		return gateway.Lease{}, fmt.Errorf("%w: held by %v", gateway.ErrFlightOwned, result[1])
	}
	epoch, err := strconv.ParseUint(fmt.Sprint(result[1]), 10, 64)
	if err != nil {
		return gateway.Lease{}, fmt.Errorf("redis ownership: supersede %s returned epoch %v: %w", silent.FlightID, result[1], err)
	}
	return gateway.Lease{FlightID: silent.FlightID, Epoch: epoch, Console: s.console}, nil
}

// Holds reports whether lease is still its flight's lease.
func (s *OwnershipStore) Holds(ctx context.Context, lease gateway.Lease) (bool, error) {
	value, err := s.redis.Raw().Get(ctx, s.leaseKey(lease.FlightID)).Result()
	if errors.Is(err, redisgo.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("redis ownership: holds %s: %w", lease.FlightID, err)
	}
	return value == held(lease.Console, lease.Epoch), nil
}
