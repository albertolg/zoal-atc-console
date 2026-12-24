package redis

import (
	"context"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// guidanceChanged records a fingerprint and reports whether it differs from
// the one recorded before, in one step.
var guidanceChanged = redisgo.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  redis.call('PEXPIRE', KEYS[1], ARGV[2])
  return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

// guidanceMarkTTL outlasts any taxi. A mark that expired only costs one
// repeat of the route.
const guidanceMarkTTL = 2 * time.Hour

// GuidanceMarkStore is the runtime's record of the guidance each position last
// published for a flight (runtime.GuidanceMarks), shared by every console so
// two replicas publish a change once.
type GuidanceMarkStore struct{ redis *Client }

func NewGuidanceMarkStore(client *Client) *GuidanceMarkStore {
	return &GuidanceMarkStore{redis: client}
}

func (g *GuidanceMarkStore) key(flightID string, role contract.Role, stationID string) string {
	return g.redis.Key("guidance-mark", flightID, string(role), stationID)
}

func (g *GuidanceMarkStore) Changed(ctx context.Context, flightID string, role contract.Role, stationID, fingerprint string) (bool, error) {
	n, err := guidanceChanged.Run(ctx, g.redis.Raw(), []string{g.key(flightID, role, stationID)},
		fingerprint, guidanceMarkTTL.Milliseconds()).Int()
	return n == 1, err
}

func (g *GuidanceMarkStore) Forget(ctx context.Context, flightID string, role contract.Role, stationID string) error {
	return g.redis.Raw().Del(ctx, g.key(flightID, role, stationID)).Err()
}
