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

// voiceTTL keeps a facility's voices for as long as anybody flies there. It is
// refreshed on every assignment and every lookup, so only a field nobody has
// called in a month forgets who sounded like whom.
const voiceTTL = 30 * 24 * time.Hour

// assignVoice gives a station the voice least used at its facility, from the
// pool it may speak in, once.
//
// The lookup and the choice are one script so two consoles hearing a station
// for the first time at the same moment agree on its voice rather than each
// picking one. A voice already held is kept only when it is in the pool: one
// assigned before the pool was the field's accent is given up for one that is.
// Ties go to the first voice at or after ARGV[2], an offset into the pool
// derived from the station, so every field's first position is not the same
// person.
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
	// A centre or an oceanic area has no airport; the station is its own
	// facility, and its voice is chosen among nobody else's.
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
