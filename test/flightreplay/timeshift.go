package flightreplay

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The shared authorities run on the wall clock, and a replay does not.
//
// A runway hold, a stand hold and a surface zone carry the moment they lapse, and the Redis
// stores turn that into a TTL against the real clock — which is right for a
// console flying aircraft now, and wrong for one replaying a flight from this
// morning. Every hold Tower asked for had "already expired" before it was
// taken, the store refused it, and every departure in the first convoy was
// held short of an empty runway with `runway_authority_unavailable`.
//
// So the replay hands the controllers authorities that speak its own time:
// each expiry is moved onto the wall clock by however far the replay is behind
// it on the way in, and back on the way out. The stores, and what they decide,
// are the production ones.

// lag is how far the replay's clock is behind the wall clock.
func (c *clock) lag() time.Duration { return time.Since(c.Now()) }

// replayRunways is the runway authority on the replay's clock.
type replayRunways struct {
	store contract.Runways
	clock *clock
}

func (r *replayRunways) Hold(ctx context.Context, hold contract.RunwayHold) (contract.RunwayHold, bool, error) {
	lag := r.clock.lag()
	hold.Until = hold.Until.Add(lag)
	standing, held, err := r.store.Hold(ctx, hold)
	if !standing.Until.IsZero() {
		standing.Until = standing.Until.Add(-lag)
	}
	return standing, held, err
}

func (r *replayRunways) Release(ctx context.Context, facility, runway, flightID string) error {
	return r.store.Release(ctx, facility, runway, flightID)
}

// replayStands is the stand authority on the replay's clock. Without it a
// replay's Ground was handed no stands at all, and sent every arrival to a gate
// nobody was holding for it.
type replayStands struct {
	store contract.Stands
	clock *clock
}

func (s *replayStands) Hold(ctx context.Context, hold contract.StandHold) (contract.StandHold, bool, error) {
	lag := s.clock.lag()
	hold.Until = hold.Until.Add(lag)
	standing, held, err := s.store.Hold(ctx, hold)
	if !standing.Until.IsZero() {
		standing.Until = standing.Until.Add(-lag)
	}
	return standing, held, err
}

func (s *replayStands) Release(ctx context.Context, facility, stand, flightID string) error {
	return s.store.Release(ctx, facility, stand, flightID)
}

// replayZones is the surface movement authority on the replay's clock.
type replayZones struct {
	store contract.SurfaceZones
	clock *clock
}

func (z *replayZones) Reserve(ctx context.Context, zones []contract.SurfaceZone) (contract.SurfaceReservation, error) {
	lag := z.clock.lag()
	shifted := make([]contract.SurfaceZone, len(zones))
	for i, zone := range zones {
		zone.Until = zone.Until.Add(lag)
		shifted[i] = zone
	}
	reservation, err := z.store.Reserve(ctx, shifted)
	for i := range reservation.Conflicts {
		reservation.Conflicts[i].Until = reservation.Conflicts[i].Until.Add(-lag)
	}
	for i := range reservation.Merging {
		reservation.Merging[i].Until = reservation.Merging[i].Until.Add(-lag)
	}
	return reservation, err
}

func (z *replayZones) Release(ctx context.Context, facility, flightID string, places ...string) error {
	return z.store.Release(ctx, facility, flightID, places...)
}

func (z *replayZones) Held(ctx context.Context, facility, flightID string) ([]contract.SurfaceZone, error) {
	lag := z.clock.lag()
	held, err := z.store.Held(ctx, facility, flightID)
	for i := range held {
		held[i].Until = held[i].Until.Add(-lag)
	}
	return held, err
}
