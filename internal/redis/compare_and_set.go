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

// The compare-and-set shapes more than one store needs.
//
// Whether something is free, and whether a record is newer than the one that
// stands, cannot be asked in one round trip and answered in another: two
// consoles would both be told yes. So each is one script, and the stores that
// ask the same question share it. A store whose rule is its own — weather
// refuses an observation no newer than the one it has, a flight plan compares
// its filing time as text, the picture treats a corrupt record as an error —
// keeps a script of its own, because those differences are decisions.

// takeHold is compare-and-set on the flight holding a key.
//
// The holder may re-take its own hold, which is what makes a reissued
// clearance and a reclaimed turn safe: they extend one hold rather than
// competing with it. Anybody else is refused and told who has it, because a
// controller that cannot say why something is unavailable has nothing to tell
// the pilot.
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

// dropIfField deletes a record only while the named field of it still has the
// value the caller knows: a release from a flight that no longer holds a
// runway must not free it for the one that does, and a withdrawal naming a
// superseded clearance must leave its successor alone.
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

// hold takes a key for one flight until a moment, and answers with the hold
// that stands: the caller's own, or the one that refused it. what names the
// resource for an operator reading the error, and name the one being held.
//
// It is a lease and not a stored flag: a console killed while holding a runway
// never gets to give it back, and a runway nothing can release is a field that
// stops working. Every hold carries its own expiry.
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
