package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/traffic"
)

// TrafficStore is traffic.Store over Redis: the newest state of every aircraft
// drawn, which is connected pilots and AI aircraft, the latter reported ahead
// of the clock.
type TrafficStore struct {
	redis *Client
}

func NewTrafficStore(client *Client) *TrafficStore { return &TrafficStore{redis: client} }

// storedParticipant wraps a traffic.Participant with the timestamp needed for fencing.
type storedParticipant struct {
	traffic.Participant
	ObservedAtMs int64 `json:"observed_at_ms"`
}

// putParticipant stores a participant unless a newer state is already held.
var putParticipant = redisgo.NewScript(`
local stored = redis.call('HGET', KEYS[1], ARGV[1])
if stored then
  local previous = cjson.decode(stored)
  if previous.observed_at_ms and tonumber(ARGV[3]) < previous.observed_at_ms then return 0 end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('PEXPIRE', KEYS[1], 3600000)
return 1
`)

func (s *TrafficStore) PutParticipant(ctx context.Context, p traffic.Participant) (bool, error) {
	if p.FlightID == "" {
		return false, nil
	}
	body, err := json.Marshal(storedParticipant{
		Participant:  p,
		ObservedAtMs: p.ObservedAt.UnixMilli(),
	})
	if err != nil {
		return false, fmt.Errorf("redis traffic: put participant %s: %w", p.FlightID, err)
	}
	applied, err := putParticipant.Run(ctx, s.redis.Raw(),
		[]string{s.redis.Key("traffic", "participants")},
		p.FlightID, body, p.ObservedAt.UnixMilli()).Int()
	if err != nil {
		return false, fmt.Errorf("redis traffic: put participant %s: %w", p.FlightID, err)
	}
	return applied == 1, nil
}

// RemoveParticipant takes a flight out of the picture at once, rather than when its
// last state is too old to draw.
func (s *TrafficStore) RemoveParticipant(ctx context.Context, flightID string) error {
	if err := s.redis.Raw().HDel(ctx, s.redis.Key("traffic", "participants"), flightID).Err(); err != nil {
		return fmt.Errorf("redis traffic: remove participant %s: %w", flightID, err)
	}
	return nil
}

func (s *TrafficStore) Participants(ctx context.Context, now time.Time, maxAge time.Duration) ([]traffic.Participant, error) {
	result, err := s.redis.Raw().HGetAll(ctx, s.redis.Key("traffic", "participants")).Result()
	if err != nil {
		return nil, fmt.Errorf("redis traffic: get participants: %w", err)
	}
	if len(result) == 0 {
		return []traffic.Participant{}, nil
	}

	var participants []traffic.Participant
	for flightID, body := range result {
		var stored storedParticipant
		if err := json.Unmarshal([]byte(body), &stored); err != nil {
			continue
		}
		p := stored.Participant
		if now.Sub(p.ObservedAt) > 10*maxAge {
			// Remove an entry far past maxAge, best effort.
			s.redis.Raw().HDel(ctx, s.redis.Key("traffic", "participants"), flightID)
			continue
		}
		if now.Sub(p.ObservedAt) <= maxAge {
			participants = append(participants, p)
		}
	}

	sort.Slice(participants, func(i, j int) bool {
		return participants[i].FlightID < participants[j].FlightID
	})

	return participants, nil
}

var _ traffic.Store = (*TrafficStore)(nil)
