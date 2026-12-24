package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

// dropIdleConsumer forgets one consumer of a group if it holds nothing and
// has not tried to read for minIdle, checked and deleted in one step.
//
// The check and the delete are one script because deleting a consumer drops
// whatever it has pending from the group's pending list, where nothing would
// ever reclaim it: a consumer that read new work between a separate check and
// the delete would take that work with it. With nothing pending there is
// nothing to lose, and a consumer that was only quiet is recreated by its
// next read.
//
// idle is the time since the consumer last tried to read (Redis 7.2 and
// later count a blocking read that returned nothing), so a live console
// reading a quiet stream is never idle for long.
var dropIdleConsumer = redisgo.NewScript(`
local ok, consumers = pcall(redis.call, 'XINFO', 'CONSUMERS', KEYS[1], ARGV[1])
if not ok then return 0 end
for _, consumer in ipairs(consumers) do
  local field = {}
  for i = 1, #consumer, 2 do field[consumer[i]] = consumer[i + 1] end
  if field['name'] == ARGV[2] then
    if tonumber(field['pending']) == 0 and tonumber(field['idle']) >= tonumber(ARGV[3]) then
      redis.call('XGROUP', 'DELCONSUMER', KEYS[1], ARGV[1], ARGV[2])
      return 1
    end
    return 0
  end
end
return 0
`)

// PruneConsumers forgets every consumer, of every group of every stream, that
// holds no pending entry and has not tried to read for idle.
//
// A console's consumer names are its instance, hostname and process, so
// every restart and every replica added consumers to some fifty groups and
// none was ever removed: the groups listed every console that had ever run.
// It reports how many were forgotten.
func (s *Streams) PruneConsumers(ctx context.Context, idle time.Duration) (int, error) {
	pattern := s.redis.Key("stream", "*")
	var cursor uint64
	pruned := 0
	for {
		keys, next, err := s.redis.Raw().ScanType(ctx, cursor, pattern, 500, "stream").Result()
		if err != nil {
			return pruned, fmt.Errorf("redis streams: scan streams to prune: %w", err)
		}
		for _, key := range keys {
			count, err := s.pruneStream(ctx, key, idle)
			pruned += count
			if err != nil {
				return pruned, err
			}
		}
		if next == 0 {
			return pruned, nil
		}
		cursor = next
	}
}

func (s *Streams) pruneStream(ctx context.Context, key string, idle time.Duration) (int, error) {
	groups, err := s.redis.Raw().XInfoGroups(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redisgo.Nil) || strings.Contains(err.Error(), "no such key") {
			return 0, nil
		}
		return 0, fmt.Errorf("redis streams: groups of %s: %w", key, err)
	}
	pruned := 0
	for _, group := range groups {
		consumers, err := s.redis.Raw().XInfoConsumers(ctx, key, group.Name).Result()
		if err != nil {
			if errors.Is(err, redisgo.Nil) {
				continue
			}
			return pruned, fmt.Errorf("redis streams: consumers of %s/%s: %w", key, group.Name, err)
		}
		for _, consumer := range consumers {
			if consumer.Pending > 0 || consumer.Idle < idle {
				continue
			}
			dropped, err := dropIdleConsumer.Run(ctx, s.redis.Raw(), []string{key},
				group.Name, consumer.Name, idle.Milliseconds()).Int()
			if err != nil && !errors.Is(err, redisgo.Nil) {
				return pruned, fmt.Errorf("redis streams: drop consumer %s of %s/%s: %w", consumer.Name, key, group.Name, err)
			}
			pruned += dropped
		}
	}
	return pruned, nil
}
