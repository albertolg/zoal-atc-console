package redis

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	// trailEvery is the closest two kept points are in time. A line on a map
	// needs a point every few seconds, not the two a second telemetry carries.
	trailEvery = 5 * time.Second
	// trailKept is the most points a flight keeps: eleven hours at trailEvery,
	// about half a megabyte at the most.
	trailKept = 8000
	// trailLinger is how long a trail outlives its last point.
	trailLinger = 2 * time.Hour
)

// extendTrail appends a point when it is at least ARGV[2] ms after the last
// one kept, and never one older: telemetry is delivered at least once, and a
// reclaimed report can arrive after a newer one.
var extendTrail = redisgo.NewScript(`
local last = redis.call('LINDEX', KEYS[1], -1)
if last then
  local at = tonumber(string.match(last, '^(%d+)'))
  if at and tonumber(ARGV[1]) - at < tonumber(ARGV[2]) then
    return 0
  end
end
redis.call('RPUSH', KEYS[1], ARGV[3])
redis.call('LTRIM', KEYS[1], -tonumber(ARGV[4]), -1)
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return 1
`)

// TrailStore keeps where each flight has been, thinned and bounded.
type TrailStore struct {
	redis *Client
	every time.Duration
}

func NewTrailStore(client *Client, every time.Duration) *TrailStore {
	if every <= 0 {
		every = trailEvery
	}
	return &TrailStore{redis: client, every: every}
}

func (s *TrailStore) key(flightID string) string { return s.redis.Key("flight-trail", flightID) }

func (s *TrailStore) Extend(ctx context.Context, flightID string, point flight.TrailPoint) error {
	if strings.TrimSpace(flightID) == "" || point.At.IsZero() {
		return errors.New("redis trail: a point needs a flight and a time")
	}
	at := geo.At(point.LatitudeDeg, point.LongitudeDeg)
	if !at.Usable() {
		return nil
	}
	onGround := "0"
	if point.OnGround {
		onGround = "1"
	}
	entry := strings.Join([]string{
		strconv.FormatInt(point.At.UnixMilli(), 10),
		strconv.FormatFloat(point.LatitudeDeg, 'f', 5, 64),
		strconv.FormatFloat(point.LongitudeDeg, 'f', 5, 64),
		strconv.FormatFloat(math.Round(point.AltitudeFtMSL), 'f', 0, 64),
		strconv.FormatFloat(math.Round(point.GroundspeedKts), 'f', 0, 64),
		onGround,
	}, ",")
	err := extendTrail.Run(ctx, s.redis.Raw(), []string{s.key(flightID)},
		point.At.UnixMilli(), s.every.Milliseconds(), entry, trailKept, trailLinger.Milliseconds()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis trail: extend %s: %w", flightID, err)
	}
	return nil
}

func (s *TrailStore) Trail(ctx context.Context, flightID string) ([]flight.TrailPoint, error) {
	entries, err := s.redis.Raw().LRange(ctx, s.key(flightID), 0, -1).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis trail: read %s: %w", flightID, err)
	}
	out := make([]flight.TrailPoint, 0, len(entries))
	for _, entry := range entries {
		fields := strings.Split(entry, ",")
		if len(fields) < 6 {
			continue
		}
		at, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		number := func(i int) float64 {
			value, _ := strconv.ParseFloat(fields[i], 64)
			return value
		}
		out = append(out, flight.TrailPoint{
			At: time.UnixMilli(at).UTC(), LatitudeDeg: number(1), LongitudeDeg: number(2),
			AltitudeFtMSL: number(3), GroundspeedKts: number(4), OnGround: fields[5] == "1",
		})
	}
	return out, nil
}

func (s *TrailStore) Forget(ctx context.Context, flightID string) error {
	if err := s.redis.Raw().Del(ctx, s.key(flightID)).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis trail: forget %s: %w", flightID, err)
	}
	return nil
}

var _ flight.Trails = (*TrailStore)(nil)
