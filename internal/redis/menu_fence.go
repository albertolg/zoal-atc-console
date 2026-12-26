package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	redisgo "github.com/redis/go-redis/v9"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// MenuFenceStore keeps, for each of a flight's cockpit slots, when the newest
// menu sent there was decided and what it offered: one hash per flight, two
// fields per role and channel, gone half an hour after the last menu, as
// offered menus are.
type MenuFenceStore struct {
	redis *Client
}

func NewMenuFenceStore(client *Client) *MenuFenceStore { return &MenuFenceStore{redis: client} }

// sendMenu drops a menu decided before the slot's newest and, unless it was
// asked for, follows something the pilot heard or carries no fingerprint, one offering what the slot was last
// sent. A menu withheld as unchanged still moves the slot's time on, so an
// older one arriving after it is still out of date.
var sendMenu = redisgo.NewScript(`
local held = redis.call('HGET', KEYS[1], ARGV[1])
if held and tonumber(held) > tonumber(ARGV[2]) then
  return 0
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
local offered = ARGV[1] .. '#offer'
if ARGV[5] ~= '1' and ARGV[4] ~= '' and redis.call('HGET', KEYS[1], offered) == ARGV[4] then
  return 0
end
redis.call('HSET', KEYS[1], offered, ARGV[4])
return 1
`)

func (s *MenuFenceStore) Send(ctx context.Context, menu atcruntime.MenuEvent) (bool, error) {
	if strings.TrimSpace(menu.FlightID) == "" {
		return false, errors.New("redis menu fence: a menu needs a flight")
	}
	field := string(menu.Role) + "|" + strconv.FormatInt(int64(menu.FrequencyHz), 10)
	wanted := "0"
	if menu.Wanted || menu.Heard != 0 {
		wanted = "1"
	}
	sent, err := sendMenu.Run(ctx, s.redis.Raw(), []string{s.redis.Key("controller-menu-sent", menu.FlightID)},
		field, menu.At.UnixMicro(), planLinger.Milliseconds(), menu.Fingerprint, wanted).Int()
	if err != nil {
		return false, fmt.Errorf("redis menu fence: %s: %w", menu.FlightID, err)
	}
	return sent == 1, nil
}

var _ panel.MenuFence = (*MenuFenceStore)(nil)
