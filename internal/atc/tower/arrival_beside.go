package tower

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival to a parallel, beside a departure.
//
// Should the arrival go around, the two climb out side by side. FAA JO 7110.65 5-8-4
// therefore lets a departure begin its roll only while the arrival is at least two
// miles from its runway, and 5-8-5 lets them go together where the runways are far
// enough apart for how their thresholds lie. Where the field reports basic VFR the
// tower sees both and keeps them apart by that (7-2-1, 3-8-3).
//
// The departure takes no hold for it, so no arrival is sent around. It waits on its
// own runway, because from there it needs a smaller gap between two arrivals. An
// arrival that has gone around is an aircraft in the air ahead (wakeAhead).

const (
	// besideArrivalMeters is the two miles of 5-8-4.
	besideArrivalMeters = 2 * metersPerNauticalMile
	// evenApartMeters is how far apart two runways with even thresholds have to be, and
	// leastApartMeters any two (5-8-5).
	evenApartMeters  = 2500 * 0.3048
	leastApartMeters = 1000 * 0.3048
	// apartPerStagger is the hundred feet for each five hundred of stagger: more where
	// the arrival's threshold is the farther, less where it is the nearer.
	apartPerStagger = 100.0 / 500.0
	// drawnMeters is what a published distance between runways can differ by as drawn.
	drawnMeters = 2.5
)

// arrivalBeside is an arrival to a parallel that a departure may not begin its roll
// beside, when that is so many seconds from now.
func (m *Module) arrivalBeside(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, seconds float64) (contract.Track, bool) {
	if len(surface.Runways) < 2 || m.visual(ctx, input) {
		return contract.Track{}, false
	}
	for _, runway := range surface.Runways {
		if len(runway.Ends) != 2 || samePavement(runway.Name(), on.name) {
			continue
		}
		for i, threshold := range runway.Ends {
			far := runway.Ends[1-i]
			other := pavement{runway: runway, name: contract.PavementName(runway.Name()), spoken: threshold.Ident}
			if !dependsOnArrivals(on, other) {
				continue
			}
			begins := threshold.Position()
			length := begins.DistanceNM(far.Position()) * metersPerNauticalMile
			for _, track := range byNow(other, m.landingHere(ctx, surface, other, input)).World.Tracks {
				kts := track.GroundspeedKts
				if kts <= 0 {
					kts = approachKts
				}
				out, landing := outOrOver(threshold, far, track)
				if landing && out > -length && out < besideArrivalMeters+kts*metersPerNauticalMile/3600*seconds {
					return track, true
				}
			}
		}
	}
	return contract.Track{}, false
}

// secondsToRoll is what a departure cleared now needs before it begins its roll.
func secondsToRoll(on pavement, ownship contract.AircraftState) float64 {
	if meters, measurable := metersFromRunway(on.runway, ownship); measurable && meters <= onTheRunwayMeters {
		return spoolingUpSeconds
	}
	return liningUpSeconds
}

// dependsOnArrivals reports a parallel used in the same direction and too near for a
// departure to go beside an arrival to it. Closer than besideMeters the two are one
// runway, and departingHere holds the departure in any weather. The thirty degrees the
// two courses have to part by as well are not looked at: no missed approach is known.
func dependsOnArrivals(on, landing pavement) bool {
	from, to, found := ends(on)
	threshold, far, landingFound := ends(landing)
	if !found || !landingFound {
		return false
	}
	start, begins := from.Position(), threshold.Position()
	course := start.BearingTo(to.Position())
	if angleBetween(course, begins.BearingTo(far.Position())) >= departureDivergingDeg {
		return false
	}
	apart, measurable := offCentreline(on.runway, begins)
	if !measurable || apart < besideMeters {
		return false
	}
	needed := evenApartMeters + alongFrom(from, course, begins)*apartPerStagger
	return apart+drawnMeters < math.Max(leastApartMeters, needed)
}

// outOrOver is how far out an aircraft in the air is on the final to threshold, less
// than nothing over its runway.
func outOrOver(threshold, far contract.RunwayEnd, track contract.Track) (float64, bool) {
	begins, position := threshold.Position(), track.Position()
	course := begins.BearingTo(far.Position())
	if track.OnGround || track.Motion != contract.MotionMoving || !position.Usable() ||
		angleBetween(track.GroundTrackDeg, course) > finalAlignedDeg {
		return 0, false
	}
	off, measurable := offCentreline(contract.Runway{Ends: []contract.RunwayEnd{threshold, far}}, position)
	return -alongFrom(threshold, course, position), measurable && off <= finalLateralMeters
}
