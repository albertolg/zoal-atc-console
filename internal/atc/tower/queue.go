package tower

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// queuedBehind is another aircraft on the ground just ahead of this one at
// the runway it is waiting for: off the pavement but nearer it, a few lengths
// away. It is the aircraft this one is queued behind at the hold line.
//
// Every departure is decided for itself, so two at one hold line each looked
// past the other. At Los Angeles SWA2527 was at the 06R line and UAL1768
// stopped behind it; with an arrival rolling out, both were told "line up and
// wait" a second apart, and UAL1768 lined up on the runway behind SWA2527.
// Only the first in the queue goes onto the runway (FAA JO 7110.65 3-9-4 is
// for the departure next to go); the one behind holds short until the one
// ahead has rolled.
func queuedBehind(on pavement, input contract.Input) (contract.Track, bool) {
	own, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable || own > heldShortMeters {
		return contract.Track{}, false
	}
	ownPosition := input.World.Ownship.Position()
	for _, track := range input.World.Tracks {
		if !track.OnGround || rolling(track) {
			continue
		}
		meters, measurable := metersFromRunway(on.runway, contract.AircraftState{
			LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg,
		})
		if !measurable || meters > own-queueAheadMeters || meters <= halfWidthMeters(on.runway) {
			// Behind or beside this one, or already on the pavement: what is
			// on the runway is the occupant's question, not the queue's.
			continue
		}
		east, north := ownPosition.OffsetMeters(track.Position())
		if math.Hypot(east, north) > queueMeters {
			continue
		}
		return track, true
	}
	return contract.Track{}, false
}

const (
	// queueMeters is how far from this aircraft the one ahead of it at the
	// same hold line can be: a few airliner lengths along the taxiway, and
	// not the next entry along the runway.
	queueMeters = 150.0
	// queueAheadMeters is how much nearer the runway the aircraft ahead has
	// to be. Two standing side by side at two entries are both first.
	queueAheadMeters = 15.0
)
