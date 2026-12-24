package redis

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// StandStore is the Redis implementation of stand authority. The hold is a
// lease, so a console that dies holding a gate does not keep it: every hold
// carries its own expiry.
type StandStore struct {
	redis *Client
}

func NewStandStore(client *Client) *StandStore { return &StandStore{redis: client} }

func (s *StandStore) key(facility, stand string) string {
	return s.redis.Key("stand-hold",
		strings.ToUpper(strings.TrimSpace(facility))+":"+strings.ToUpper(strings.TrimSpace(stand)))
}

func (s *StandStore) Hold(ctx context.Context, taking contract.StandHold) (contract.StandHold, bool, error) {
	if err := taking.Validate(); err != nil {
		return contract.StandHold{}, false, err
	}
	return hold(ctx, s.redis, "stand", taking.Key(), s.key(taking.Facility, taking.Stand),
		taking, taking.FlightID, taking.Until)
}

func (s *StandStore) Release(ctx context.Context, facility, stand, flightID string) error {
	return release(ctx, s.redis, "stand", stand, s.key(facility, stand), flightID)
}
