package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Joining a final from across a parallel's.
//
// Two established on parallel finals are lawfully side by side (FAA JO 7110.65 5-9-7).
// One that crosses the other final on the way to its own is not established on anything,
// and keeps three miles or a thousand feet from the arrival cleared for that parallel
// until it is.

// meetsAcross reports an arrival cleared for a parallel whose final this aircraft crosses,
// that it would lose separation with before it joins its own. This one flies its turn, and
// the other joins the final it was cleared for.
func (m *Module) meetsAcross(ctx context.Context, turned contract.Input, f final, flown contract.AircraftState, levelFt int) bool {
	if m.landing == nil || m.surfaces == nil {
		return false
	}
	places, _, err := m.landing.Landing(ctx, turned.Station.Facility)
	if err != nil {
		return false
	}
	surface, found, err := m.surfaces.Surface(ctx, turned.Station.Facility)
	if err != nil || !found {
		return false
	}
	crossed := map[string]final{}
	for _, end := range parallelEnds(surface, f) {
		if parallel := f.shiftedTo(end); f.liesAcross(parallel, flown) {
			crossed[parallel.runway] = parallel
		}
	}
	if len(crossed) == 0 {
		return false
	}
	own := contract.Projected{FromFt: flown.AltitudeFtMSL, TargetFt: float64(levelFt), Path: f.turnedOnto(flown)}
	until := turnBegins + turningWindow/2 + f.timeToJoin(turned.World.Ownship)
	return slices.ContainsFunc(m.others(ctx, turned), func(other otherAircraft) bool {
		at := slices.IndexFunc(places, func(place contract.LandingPlace) bool {
			return place.FlightID == other.Track.FlightID && place.Cleared && place.Until.After(turned.Since())
		})
		if at < 0 {
			return false
		}
		parallel, across := crossed[contract.NormalizeRunway(places[at].Runway)]
		if !across {
			return false
		}
		theirs := contract.Projected{FromFt: other.Track.AltitudeFtMSL, TargetFt: other.TargetFt, Path: parallel.onto(trackState(other.Track))}
		_, lost := minima.LossBetween(own, theirs, until)
		return lost
	})
}

// shiftedTo is this final moved to a parallel's threshold.
func (f *final) shiftedTo(end contract.RunwayEnd) final {
	shifted := *f
	shifted.runway = contract.NormalizeRunway(end.Ident)
	shifted.thresholdLat, shifted.thresholdLon = end.LatitudeDeg, end.LongitudeDeg
	return shifted
}

// liesAcross reports a parallel's final between an aircraft and this one.
func (f *final) liesAcross(parallel final, aircraft contract.AircraftState) bool {
	_, left := f.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	_, beyond := parallel.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	return left != 0 && math.Signbit(left) == math.Signbit(beyond) && math.Abs(beyond) < math.Abs(left)
}

// turnedOnto is the way an aircraft flies that is now told to join the final: on while it
// is said, round the turn, and down the final.
func (f *final) turnedOnto(aircraft contract.AircraftState) contract.Path {
	straight, begins := aircraft.Straight(), aircraft
	at := straight(turnBegins)
	begins.LatitudeDeg, begins.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
	turn := throughTurn(begins, f.interceptHeading(aircraft), f.onto)
	return func(elapsed time.Duration) geo.Point {
		if elapsed < turnBegins {
			return straight(elapsed)
		}
		return turn(elapsed - turnBegins)
	}
}
