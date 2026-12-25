package redis

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// voiceTTL is how long a facility's voices are kept after the last assignment
// or lookup, which refreshes it.
const voiceTTL = 30 * 24 * time.Hour

// assignVoice gives a station the least used voice at its facility, from the
// pool it may speak in, and keeps it.
//
// The lookup and the choice are one script so two consoles hearing a station
// for the first time at once agree on its voice. A voice already held is kept
// only while it is in the pool, so a station whose accent changes gets a new
// one. Ties go to the first voice at or after ARGV[2], an offset into the pool
// derived from the station, so that the first position at every field does not
// get the same voice.
var assignVoice = redisgo.NewScript(`
local pool = {}
local inPool = {}
for i = 4, #ARGV do
  local v = tonumber(ARGV[i])
  pool[#pool + 1] = v
  inPool[v] = true
end
local held = tonumber(redis.call('HGET', KEYS[1], ARGV[1]))
if held and inPool[held] then
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
  return held
end
local used = {}
for _, v in ipairs(pool) do used[v] = 0 end
local all = redis.call('HGETALL', KEYS[1])
for i = 1, #all, 2 do
  if all[i] ~= ARGV[1] then
    local n = tonumber(all[i + 1])
    if n and used[n] then used[n] = used[n] + 1 end
  end
end
local start = tonumber(ARGV[2])
local best, fewest = nil, nil
for i = 0, #pool - 1 do
  local voice = pool[((start + i) % #pool) + 1]
  if fewest == nil or used[voice] < fewest then
    best, fewest = voice, used[voice]
  end
end
redis.call('HSET', KEYS[1], ARGV[1], best)
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return best
`)

// VoiceStore is the shared record of which voice each station speaks in.
type VoiceStore struct{ redis *Client }

func NewVoiceStore(client *Client) *VoiceStore { return &VoiceStore{redis: client} }

func (s *VoiceStore) Voice(ctx context.Context, facility, station string, pool []int) (int, error) {
	station = strings.TrimSpace(station)
	if station == "" {
		return 0, errors.New("redis voice: station is required")
	}
	if len(pool) == 0 {
		return 0, errors.New("redis voice: no voices to assign")
	}
	// A centre or an oceanic area has no airport, so the station is its own
	// facility and shares its voices with no other.
	scope := strings.TrimSpace(facility)
	if scope == "" {
		scope = station
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(station))
	args := []any{station, int(hash.Sum32() % uint32(len(pool))), voiceTTL.Milliseconds()}
	for _, voice := range pool {
		args = append(args, voice)
	}
	voice, err := assignVoice.Run(ctx, s.redis.Raw(), []string{s.redis.Key("voices", scope)}, args...).Int()
	if err != nil {
		return 0, fmt.Errorf("redis voice: %s at %s: %w", station, scope, err)
	}
	return voice, nil
}
