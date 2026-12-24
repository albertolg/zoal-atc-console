package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// defaultObservationTTL is well past the point where an observation is worth
// reading out, so a station that stops reporting disappears rather than
// lingering as an hour-old altimeter setting.
const defaultObservationTTL = 3 * time.Hour

// WeatherStore keeps the newest observation per station.
//
// Reports arrive from every connected aircraft, each carrying the whole world,
// so the same observation is offered many times and older files arrive after
// newer ones. The store fences on observation time: a report only replaces what
// is stored when the weather it describes is newer, which is the same rule
// surveillance uses for a position.
type WeatherStore struct {
	redis *Client
	ttl   time.Duration
}

func NewWeatherStore(client *Client, ttl time.Duration) *WeatherStore {
	if ttl <= 0 {
		ttl = defaultObservationTTL
	}
	return &WeatherStore{redis: client, ttl: ttl}
}

func (s *WeatherStore) key(station string) string {
	return s.redis.Key("weather", "observation", strings.ToUpper(strings.TrimSpace(station)))
}

// recordObservation replaces what is stored only when this observation is of
// later weather, so a late-arriving older file cannot undo a newer one.
var recordObservation = redisgo.NewScript(`
local stored = redis.call('GET', KEYS[1])
if stored then
  local previous = cjson.decode(stored)
  if previous.observed_at_unix and tonumber(ARGV[2]) <= previous.observed_at_unix then
    return 0
  end
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3])
return 1
`)

// stored wraps an observation with the comparable timestamp the fence needs.
type stored struct {
	contract.Observation
	ObservedAtUnix int64 `json:"observed_at_unix"`
}

// Record stores one observation, returning whether it was newer than what was
// already there.
func (s *WeatherStore) Record(ctx context.Context, observation contract.Observation) (bool, error) {
	if strings.TrimSpace(observation.Station) == "" {
		return false, fmt.Errorf("redis weather: observation has no station")
	}
	body, err := json.Marshal(stored{
		Observation: observation, ObservedAtUnix: observation.ObservedAt.Unix(),
	})
	if err != nil {
		return false, fmt.Errorf("redis weather: encode observation: %w", err)
	}
	applied, err := recordObservation.Run(ctx, s.redis.Raw(),
		[]string{s.key(observation.Station)},
		body, observation.ObservedAt.Unix(), s.ttl.Milliseconds()).Int()
	if err != nil {
		return false, fmt.Errorf("redis weather: record %s: %w", observation.Station, err)
	}
	return applied == 1, nil
}

// Observed answers the controller-facing port. A station nothing has reported
// for is absent rather than fair weather.
func (s *WeatherStore) Observed(ctx context.Context, station string) (contract.Observation, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.key(station)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return contract.Observation{}, false, nil
	}
	if err != nil {
		return contract.Observation{}, false, fmt.Errorf("redis weather: load %s: %w", station, err)
	}
	var observation stored
	if err := json.Unmarshal(body, &observation); err != nil {
		return contract.Observation{}, false, fmt.Errorf("redis weather: corrupt observation: %w", err)
	}
	return observation.Observation, true, nil
}
