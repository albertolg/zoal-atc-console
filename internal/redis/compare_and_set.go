package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// The compare-and-set scripts more than one store needs.
//
// A check and the write that depends on it must be one script, or two consoles
// could both pass the check. Stores with a different rule keep a script of
// their own: weather refuses an observation no newer than the one it has, a
// flight plan compares its filing time as text, and the picture treats a
// corrupt record as an error.

// takeHold is compare-and-set on the flight holding a key.
//
// The holder may re-take its own hold, so a reissued clearance or a reclaimed
// turn extends it. Anybody else is refused and told who has it, so the
// controller can tell the pilot why it is unavailable.
var takeHold = redisgo.NewScript(`
local held = redis.call('GET', KEYS[1])
if held then
  local current = cjson.decode(held)
  if current['flight_id'] ~= ARGV[2] then
    return {0, held}
  end
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3])
return {1, ARGV[1]}
`)

// dropIfField deletes a record only while the named field still has the value
// the caller knows: a late release must not free a runway another flight now
// holds, and a withdrawal naming a superseded clearance must leave its
// successor alone.
var dropIfField = redisgo.NewScript(`
local held = redis.call('GET', KEYS[1])
if not held then
  return 0
end
if cjson.decode(held)[ARGV[1]] ~= ARGV[2] then
  return 0
end
return redis.call('DEL', KEYS[1])
`)

// dropIfHolder deletes a lease only while this owner still holds it, so a
// holder that overran its lease cannot release one somebody else has taken.
var dropIfHolder = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`)

// writeIfNotOlder keeps the newer of two records. The record carries its own
// moment as a number in the named field, because the fence is compared inside
// Redis; one that stands with a later moment is left, and one no later is
// replaced.
var writeIfNotOlder = redisgo.NewScript(`
local held = redis.call('GET', KEYS[1])
if held then
  local current = cjson.decode(held)
  if tonumber(current[ARGV[4]]) > tonumber(ARGV[2]) then
    return 0
  end
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3])
return 1
`)

// hold takes a key for one flight until a moment, and returns the hold that
// stands: the caller's own, or the one that refused it. what names the kind of
// resource in errors, and name the one being held.
//
// Every hold is a lease with its own expiry, so a console killed while holding
// a runway does not block it for ever.
func hold[T any](ctx context.Context, client *Client, what, name, key string,
	record T, flightID string, until time.Time) (T, bool, error) {

	var none T
	ttl := time.Until(until)
	if ttl <= 0 {
		return none, false, fmt.Errorf("redis %s: hold on %s has already expired", what, name)
	}
	body, err := json.Marshal(record)
	if err != nil {
		return none, false, fmt.Errorf("redis %s: encode hold: %w", what, err)
	}
	result, err := takeHold.Run(ctx, client.Raw(), []string{key},
		string(body), flightID, ttl.Milliseconds()).Slice()
	if err != nil {
		return none, false, fmt.Errorf("redis %s: hold %s: %w", what, name, err)
	}
	if len(result) != 2 {
		return none, false, fmt.Errorf("redis %s: hold %s returned %d values", what, name, len(result))
	}
	taken, _ := result[0].(int64)
	var standing T
	if err := json.Unmarshal([]byte(fmt.Sprint(result[1])), &standing); err != nil {
		return none, false, fmt.Errorf("redis %s: decode hold on %s: %w", what, name, err)
	}
	return standing, taken == 1, nil
}

// release gives a hold back, if this flight still has it.
func release(ctx context.Context, client *Client, what, name, key, flightID string) error {
	if strings.TrimSpace(flightID) == "" {
		return fmt.Errorf("redis %s: release needs a flight", what)
	}
	err := dropIfField.Run(ctx, client.Raw(), []string{key}, "flight_id", flightID).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis %s: release %s: %w", what, name, err)
	}
	return nil
}
