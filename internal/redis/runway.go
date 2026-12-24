package redis

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// RunwayStore is the Redis implementation of runway authority.
//
// The hold is a lease and not a stored flag for the same reason ownership is: a
// console killed while holding a runway never gets to give it back, and a
// runway nothing can release is a field that stops working. Every hold carries
// its own expiry, so the worst an abandoned turn can do is keep one runway busy
// until the clearance it would have issued could not have been flown anyway.
type RunwayStore struct {
	redis *Client
}

func NewRunwayStore(client *Client) *RunwayStore { return &RunwayStore{redis: client} }

func (s *RunwayStore) key(facility, runway string) string {
	return s.redis.Key("runway-hold",
		strings.ToUpper(strings.TrimSpace(facility))+":"+contract.PavementName(runway))
}

func (s *RunwayStore) Hold(ctx context.Context, taking contract.RunwayHold) (contract.RunwayHold, bool, error) {
	if err := taking.Validate(); err != nil {
		return contract.RunwayHold{}, false, err
	}
	return hold(ctx, s.redis, "runway", taking.Key(), s.key(taking.Facility, taking.Runway),
		taking, taking.FlightID, taking.Until)
}

func (s *RunwayStore) Release(ctx context.Context, facility, runway, flightID string) error {
	return release(ctx, s.redis, "runway", runway, s.key(facility, runway), flightID)
}
