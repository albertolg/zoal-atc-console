package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// HearingStore is frequency.Hearings over Redis. It keeps three kinds of key:
//
// key("frequency", "hearing", <id>) is the set of listeners still to hear one
// thing said. It expires when the wait for it would have ended.
//
// key("frequency", "hearing-on", <hz>) is a sorted set of the ids said on a
// channel, scored by when each lapses, so a channel can be asked whether
// anything on it is still owed.
//
// key("frequency", "hearing-at", <id>) is where it was said.
type HearingStore struct {
	redis *Client
}

var _ frequency.Hearings = (*HearingStore)(nil)

func NewHearingStore(client *Client) *HearingStore { return &HearingStore{redis: client} }

func (s *HearingStore) key(id string) string { return s.redis.Key("frequency", "hearing", id) }

func (s *HearingStore) siteKey(id string) string { return s.redis.Key("frequency", "hearing-at", id) }

func (s *HearingStore) channelKey(channel contract.FrequencyHz) string {
	return s.redis.Key("frequency", "hearing-on", strconv.FormatInt(int64(channel), 10))
}

// Expect adds the listeners, sets the set's expiry and files the id and its
// site under its channel, in one transaction so a set never exists without either.
func (s *HearingStore) Expect(ctx context.Context, id string, channel contract.FrequencyHz, site frequency.Site, listeners []string, lasts time.Duration) error {
	if len(listeners) == 0 {
		return nil
	}
	if lasts <= 0 {
		lasts = frequency.LongestHearing
	}
	members := make([]any, len(listeners))
	for i, listener := range listeners {
		members[i] = listener
	}
	key := s.key(id)
	now := time.Now()
	pipe := s.redis.Raw().TxPipeline()
	pipe.SAdd(ctx, key, members...)
	pipe.PExpire(ctx, key, lasts)
	if channel != 0 {
		pipe.Set(ctx, s.siteKey(id), site.String(), lasts)
		on := s.channelKey(channel)
		pipe.ZAdd(ctx, on, redisgo.Z{Score: float64(now.Add(lasts).UnixMilli()), Member: id})
		pipe.ZRemRangeByScore(ctx, on, "-inf", strconv.FormatInt(now.UnixMilli(), 10))
		pipe.PExpire(ctx, on, max(lasts, frequency.LongestHearing))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis hearing: expect %s: %w", id, err)
	}
	return nil
}

func (s *HearingStore) Heard(ctx context.Context, id, listener string) error {
	if err := s.redis.Raw().SRem(ctx, s.key(id), listener).Err(); err != nil {
		return fmt.Errorf("redis hearing: %s heard %s: %w", listener, id, err)
	}
	return nil
}

func (s *HearingStore) Owed(ctx context.Context, id string) ([]string, error) {
	owed, err := s.redis.Raw().SMembers(ctx, s.key(id)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis hearing: owed %s: %w", id, err)
	}
	return owed, nil
}

// OwedOn reads the channel's ids that have not lapsed, were said in range
// of site and who owes each, and forgets the ones nobody owes any more.
func (s *HearingStore) OwedOn(ctx context.Context, channel contract.FrequencyHz, site frequency.Site) (map[string][]string, error) {
	on := s.channelKey(channel)
	raw := s.redis.Raw()
	if err := raw.ZRemRangeByScore(ctx, on, "-inf", strconv.FormatInt(time.Now().UnixMilli(), 10)).Err(); err != nil {
		return nil, fmt.Errorf("redis hearing: owed on %d: %w", channel, err)
	}
	ids, err := raw.ZRange(ctx, on, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("redis hearing: owed on %d: %w", channel, err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	pipe := raw.Pipeline()
	reads := make([]*redisgo.StringSliceCmd, len(ids))
	siteKeys := make([]string, len(ids))
	for i, id := range ids {
		reads[i] = pipe.SMembers(ctx, s.key(id))
		siteKeys[i] = s.siteKey(id)
	}
	sites := pipe.MGet(ctx, siteKeys...)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis hearing: owed on %d: %w", channel, err)
	}
	owed := map[string][]string{}
	var done []any
	for i, id := range ids {
		listeners := reads[i].Val()
		if len(listeners) == 0 {
			done = append(done, id)
			continue
		}
		written, _ := sites.Val()[i].(string)
		if at, ok := frequency.ParseSite(written); ok && !site.Reaches(at, channel) {
			continue
		}
		owed[id] = listeners
	}
	if len(done) > 0 {
		_ = raw.ZRem(ctx, on, done...).Err()
	}
	return owed, nil
}
