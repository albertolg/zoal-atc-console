package redis

import (
	"context"
	"strconv"
	"time"
)

// DashboardThrottleStore keeps the dashboard's read counts in Redis, so every
// console behind the load balancer counts one client once and agrees on which
// clients are marked as crawling (#1183, middleware.ThrottleStore).
//
// Windows are fixed, keyed by the window they fall in, and expire on their
// own: nothing here has to be cleaned up.
type DashboardThrottleStore struct {
	redis *Client
	now   func() time.Time
}

func NewDashboardThrottleStore(client *Client) *DashboardThrottleStore {
	return &DashboardThrottleStore{redis: client, now: time.Now}
}

func (t *DashboardThrottleStore) windowKey(kind, key string, window time.Duration) string {
	bucket := t.now().UnixNano() / int64(window)
	return t.redis.Key("dashboard-throttle", kind, key, strconv.FormatInt(bucket, 10))
}

func (t *DashboardThrottleStore) Count(ctx context.Context, key string, window time.Duration) (int64, error) {
	k := t.windowKey("count", key, window)
	pipe := t.redis.Raw().TxPipeline()
	incr := pipe.Incr(ctx, k)
	pipe.Expire(ctx, k, 2*window)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return incr.Val(), nil
}

func (t *DashboardThrottleStore) Distinct(ctx context.Context, key, member string, window time.Duration) (int64, error) {
	k := t.windowKey("distinct", key, window)
	pipe := t.redis.Raw().TxPipeline()
	pipe.SAdd(ctx, k, member)
	size := pipe.SCard(ctx, k)
	pipe.Expire(ctx, k, 2*window)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return size.Val(), nil
}

func (t *DashboardThrottleStore) Mark(ctx context.Context, key string, ttl time.Duration) error {
	return t.redis.Raw().Set(ctx, t.redis.Key("dashboard-throttle", "marked", key), "1", ttl).Err()
}

func (t *DashboardThrottleStore) Marked(ctx context.Context, key string) (bool, error) {
	n, err := t.redis.Raw().Exists(ctx, t.redis.Key("dashboard-throttle", "marked", key)).Result()
	return n > 0, err
}
