package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// OfferedMenuStore keeps the newest menu each position offered each flight:
// one hash per flight, one field per position, gone half an hour after the
// last menu, as plans are. Routing reads it to tell a call two seats on one
// channel both offered from one only the pressed seat did.
type OfferedMenuStore struct {
	redis *Client
}

func NewOfferedMenuStore(client *Client) *OfferedMenuStore { return &OfferedMenuStore{redis: client} }

func (s *OfferedMenuStore) key(flightID string) string {
	return s.redis.Key("controller-menu-offered", flightID)
}

func offeredField(role contract.Role, stationID string) string { return string(role) + "|" + stationID }

// keepNewer writes a menu unless the one held was read from a newer state of
// the role: two consoles answering one cockpit may publish out of order.
var keepNewer = redisgo.NewScript(`
local held = redis.call('HGET', KEYS[1], ARGV[1])
if held then
  local ok, decoded = pcall(cjson.decode, held)
  if ok and decoded.state_version and tonumber(decoded.state_version) > tonumber(ARGV[3]) then
    return 0
  end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[4])
return 1
`)

// KeepMenu replaces a position's menu for a flight.
func (s *OfferedMenuStore) KeepMenu(ctx context.Context, menu atcruntime.MenuEvent) error {
	if strings.TrimSpace(menu.FlightID) == "" {
		return errors.New("redis menu: a menu needs a flight")
	}
	body, err := json.Marshal(menu)
	if err != nil {
		return err
	}
	err = keepNewer.Run(ctx, s.redis.Raw(), []string{s.key(menu.FlightID)},
		offeredField(menu.Role, menu.StationID), body, menu.StateVersion, planLinger.Milliseconds()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis menu: keep %s: %w", menu.FlightID, err)
	}
	return nil
}

// OfferedMenu is the menu a position last offered a flight.
func (s *OfferedMenuStore) OfferedMenu(ctx context.Context, flightID string, role contract.Role, stationID string) (contract.Menu, bool, error) {
	body, err := s.redis.Raw().HGet(ctx, s.key(flightID), offeredField(role, stationID)).Result()
	if errors.Is(err, redisgo.Nil) {
		return contract.Menu{}, false, nil
	}
	if err != nil {
		return contract.Menu{}, false, fmt.Errorf("redis menu: read %s: %w", flightID, err)
	}
	var menu atcruntime.MenuEvent
	if err := json.Unmarshal([]byte(body), &menu); err != nil {
		return contract.Menu{}, false, nil
	}
	return menu.Menu, true, nil
}

var _ atcruntime.MenuSink = (*OfferedMenuStore)(nil)
