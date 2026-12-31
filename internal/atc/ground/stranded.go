package ground

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival that has left the runway stands at the end of its exit until it has a taxi
// route, often on the taxiway beside the runway. It is across the way of anybody who
// comes along there, and does not move out of it before it has heard its route.

// notMoved marks, among the pavement a flight holds, that it still stands where it was
// given its route. Every flight has its own, so it refuses nobody anything: it tells the
// others that this one is not in a queue going their way yet.
const notMoved = "not moved since its route "

const eventTaxiBegun = "ground.taxi_begun"

// taxiBegun is an aircraft moving off with the route it was standing for.
type taxiBegun struct{}

func notMovedMark(input contract.Input) contract.SurfaceZone {
	return contract.SurfaceZone{
		Facility: input.Station.Facility, FlightID: input.Flight.ID, Place: notMoved + input.Flight.ID,
		Movement: input.Flight.ID, Purpose: "standing", Until: input.Since().Add(routeAuthority),
	}
}

// markStanding marks an arrival given its route where it stands, and reports whether it did.
func (m *Module) markStanding(ctx context.Context, input contract.Input, inbound bool) bool {
	if m.zones == nil || !inbound || input.World.Ownship.GroundspeedKts > spacingMovingKts {
		return false
	}
	marked, err := m.zones.Reserve(ctx, []contract.SurfaceZone{notMovedMark(input)})
	return err == nil && marked.Granted
}

// begins takes the mark away from an aircraft that has moved off.
func (m *Module) begins(ctx context.Context, rec *recorder, state State, input contract.Input) {
	if state.Taxi == nil || !state.Taxi.Standing || input.World.Ownship.GroundspeedKts <= spacingMovingKts {
		return
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, notMovedMark(input).Place)
	rec.Add(eventTaxiBegun, taxiBegun{})
}

// stranded reports an aircraft standing at this field that is not on its way anywhere: it
// has no pavement to go over, or has not moved since it was given it. One at the runway
// this route ends at is in Tower's queue instead.
func (m *Module) stranded(ctx context.Context, field *diagram, input contract.Input, track contract.Track, path []string) bool {
	taxiing := m.taxiing(ctx, input)
	if taxiing == nil || track.FlightID == "" || !standingStill(track, input) || queuedAtEnd(field, track, path) {
		return false
	}
	held, known := taxiing(track.FlightID)
	if !known {
		return false
	}
	for _, zone := range held {
		if zone.Place == notMoved+track.FlightID {
			return true
		}
	}
	return len(held) == 0
}
