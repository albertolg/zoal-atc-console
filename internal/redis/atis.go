package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// letterLinger bounds how long a field's information letter outlives the last
// time anybody asked for it: long enough to keep its place in the alphabet
// through a quiet period, after which the field starts again at Alpha.
const letterLinger = 12 * time.Hour

// advanceLetter compares the conditions with those the letter was issued for
// and advances the letter when they changed.
//
// The comparison and the advance are one script because two consoles serving
// one field may ask at the same moment and must get one letter.
//
// Unchanged conditions return the current letter and refresh its expiry. A
// changed fingerprint moves one letter on, wrapping at Z.
var advanceLetter = redisgo.NewScript(`
local held = redis.call('HMGET', KEYS[1], 'letter', 'fingerprint')
local letter, fingerprint = held[1], held[2]
if letter and fingerprint == ARGV[1] then
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
  return letter
end
local alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ'
local next = 'A'
if letter then
  local at = string.find(alphabet, letter, 1, true)
  if at then
    next = string.sub(alphabet, (at % 26) + 1, (at % 26) + 1)
  end
end
redis.call('HSET', KEYS[1], 'letter', next, 'fingerprint', ARGV[1], 'at', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return next
`)

// ATISStore keeps the information letter each field is broadcasting under.
//
// Only the letter is stored here. The conditions behind it are the field's
// observation and runway configuration, which other stores own.
type ATISStore struct {
	redis *Client
}

func NewATISStore(client *Client) *ATISStore { return &ATISStore{redis: client} }

func (s *ATISStore) key(facility string) string {
	return s.redis.Key("atis-letter", facility)
}

// Letter is the letter these conditions are being broadcast under.
func (s *ATISStore) Letter(ctx context.Context, facility, fingerprint string) (string, error) {
	facility = strings.ToUpper(strings.TrimSpace(facility))
	if facility == "" {
		return "", errors.New("redis atis: a letter needs a facility")
	}
	if strings.TrimSpace(fingerprint) == "" {
		return "", errors.New("redis atis: a letter needs conditions to stand for")
	}
	letter, err := advanceLetter.Run(ctx, s.redis.Raw(), []string{s.key(facility)},
		fingerprint, time.Now().UTC().Format(time.RFC3339Nano),
		letterLinger.Milliseconds()).Text()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return "", fmt.Errorf("redis atis: letter for %s: %w", facility, err)
	}
	return letter, nil
}
