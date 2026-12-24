package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ClaimStore answers "was I the first to say so?" for a set of names, across
// every console sharing one Redis.
//
// Two facts about AI traffic need that answer and nothing more: which console
// flies a timetable flight today (#1079: every console ran its own spawner,
// and a restarted one flew the same flights again under new IDs), and which
// console ends the session of a flight whose console died. A claim lapses after
// its TTL, so a name nobody gives back is not held for ever.
type ClaimStore struct {
	redis *Client
	kind  string
	ttl   time.Duration
}

// NewClaimStore is the claims of one kind, each held for ttl.
func NewClaimStore(client *Client, kind string, ttl time.Duration) (*ClaimStore, error) {
	if client == nil || strings.TrimSpace(kind) == "" || ttl <= 0 {
		return nil, errors.New("redis claim: a claim store needs a client, a kind and a TTL")
	}
	return &ClaimStore{redis: client, kind: kind, ttl: ttl}, nil
}

func (s *ClaimStore) key(name string) string { return s.redis.Key(s.kind, name) }

// Claim takes name for holder, and reports whether it was free.
func (s *ClaimStore) Claim(ctx context.Context, name, holder string) (bool, error) {
	if strings.TrimSpace(name) == "" {
		return false, errors.New("redis claim: a claim needs a name")
	}
	won, err := s.redis.Raw().SetNX(ctx, s.key(name), holder, s.ttl).Result()
	if err != nil {
		return false, fmt.Errorf("redis claim: %s %s: %w", s.kind, name, err)
	}
	return won, nil
}

// Unclaim gives name back, whoever holds it.
func (s *ClaimStore) Unclaim(ctx context.Context, name string) error {
	if err := s.redis.Raw().Del(ctx, s.key(name)).Err(); err != nil {
		return fmt.Errorf("redis claim: give back %s %s: %w", s.kind, name, err)
	}
	return nil
}
