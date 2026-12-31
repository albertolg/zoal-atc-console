package tower

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// How long a crossing has the runway, and so how far out an arrival has to be for it.
//
// Three miles is 76 seconds at 142 knots. An arrival whose runway is not free at
// goAroundMeters goes around, so a crossing has 51 of them. One across the pavement needs
// about 45. One round the end of the runway starts farther from the centreline and needs up
// to 80.

const (
	// crossingStartSeconds is from the crossing being given to the aircraft moving: the words,
	// the readback and the engines. Nine in ten of 51 at Denver needed no more.
	crossingStartSeconds = 20.0
	// crossingMetersPerSecond is 15 knots, the middle of the same 51.
	crossingMetersPerSecond = 15 * metersPerNauticalMile / 3600
)

// arrivalBeforeAcross is an arrival that would be at goAroundMeters before this aircraft, if
// cleared across now, was clear of the runway, and how far out it is. Never one farther than
// that, and always one inside finalMeters.
func arrivalBeforeAcross(surface contract.Surface, on pavement, input contract.Input, crossing Crossing) (contract.Track, float64, bool) {
	if track, meters, inbound := onFinal(on.runway, input); inbound {
		return track, meters, true
	}
	if crossing.Passing != nil || len(on.runway.Ends) != 2 {
		// One that stays on this side is not on the runway at all.
		return contract.Track{}, 0, false
	}
	seconds := crossingStartSeconds + metersAcross(surface, on.runway, input.World.Ownship)/crossingMetersPerSecond
	for _, track := range input.World.Tracks {
		for i, threshold := range on.runway.Ends {
			out, inbound := outOnFinal(threshold, on.runway.Ends[1-i], track, finalLateralMeters)
			if inbound && out <= roomIn(track, seconds) {
				return track, out, true
			}
		}
	}
	return contract.Track{}, 0, false
}

// roomIn is how far out this arrival has to be to come no nearer than goAroundMeters in so
// long, and never less than finalMeters.
func roomIn(arrival contract.Track, seconds float64) float64 {
	kts := arrival.GroundspeedKts
	if kts <= 0 {
		kts = approachKts
	}
	return max(finalMeters, goAroundMeters+kts*metersPerNauticalMile/3600*seconds)
}

// metersAcross is how far an aircraft taxis until its crossing is over (acrossAndClear):
// past the line on the far side, or, where it goes round the end of the runway, to the other
// side of the centreline.
func metersAcross(surface contract.Surface, runway contract.Runway, ownship contract.AircraftState) float64 {
	at := ownship.Position()
	near := metersFromCentreline(runway, at)
	if meters, measurable := metersFromRunway(runway, ownship); measurable && math.Sqrt(max(0, meters*meters-near*near)) > vacatedMeters {
		// So far past the end that it is clear of the runway all the way.
		return near
	}
	line, found := lineBeyondMeters(surface, runway, at)
	if !found {
		return near + vacatedMeters
	}
	return near + line + tailClearMeters
}

// lineBeyondMeters is how far from the runway its hold line is on the other side from here: the
// nearest of them to this aircraft.
func lineBeyondMeters(surface contract.Surface, runway contract.Runway, at geo.Point) (float64, bool) {
	side := sideOf(runway, at)
	best, bestMeters, found := 0.0, 0.0, false
	for _, node := range surface.Nodes {
		if !holdsFor(node, runway) || sideOf(runway, node.Position()) != -side {
			continue
		}
		position := node.Position()
		meters := position.SurfaceMeters(at)
		if meters > 2*heldShortMeters || found && meters >= bestMeters {
			continue
		}
		best, bestMeters, found = metersFromCentreline(runway, position), meters, true
	}
	return best, found
}
