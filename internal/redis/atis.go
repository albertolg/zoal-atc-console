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
// time anybody asked for it.
//
// Long enough that a facility worked through a quiet afternoon keeps its place
// in the alphabet, and short enough that a field nobody has flown to for days
// starts again at information Alpha rather than at wherever it stopped.
const letterLinger = 12 * time.Hour

// advanceLetter is the whole of the letter's behaviour, done in one place
// because it has to be atomic.
//
// Two consoles serving one field will ask about the same conditions at the same
// moment, and the answer has to be one letter. Read-then-write would give them
// each their own: both would see information Bravo, both would find the
// conditions changed, and both would advance to Charlie independently — which
// is fine — or, worse, one would advance while the other wrote Bravo back over
// it. The comparison and the advance are one step here for that reason.
//
// Unchanged conditions return the letter that stands and refresh its life. A
// changed fingerprint moves one letter on and wraps at Z, which is what a
// facility does: the alphabet is a sequence and not a count, and nobody is
// counting how many times the weather changed today.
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
// Only the letter. The conditions behind it are the field's own observation and
// its own runway configuration, both of which are already stored by the things
// that own them; what lives here is the one fact nothing else can answer,
// because X-Plane publishes an ATIS frequency and no ATIS.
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
