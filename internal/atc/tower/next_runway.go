package tower

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	// turnedMeters is how far ahead of an aircraft is looked to tell whether it is
	// turned toward a runway or away from it.
	turnedMeters = 50.0
	// turnedShare is how much of that distance has to be toward the runway or away
	// from it: 30 degrees off the line of it. One taxiing beside it is neither.
	turnedShare = 0.5
)

// atTheNextRunway reports a crossing aircraft that never went onto the runway or
// round the end of it, and has stopped at the hold line of another one. Its taxi
// only passed a hold line for this runway, on a taxiway beside it.
//
// It has left the place it was cleared from, is more than vacatedMeters from this
// runway and is turned away from it, toward the other. It cannot come back to this
// one without a clearance for the other, so the crossing is over. One stopped
// anywhere else can still be on its way across.
func atTheNextRunway(surface contract.Surface, crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	if meters <= vacatedMeters || ownship.GroundspeedKts > stoppedKts || !startedOff(crossing, ownship) ||
		towardTheLineOf(runway, ownship) > -turnedShare {
		return false
	}
	here := ownship.Position()
	for _, node := range surface.Nodes {
		at := node.Position()
		if node.Kind != contract.SurfaceRunwayHold || runway.Designates(node.Runway) || at.SurfaceMeters(here) > atHoldLineMeters {
			continue
		}
		if crossing.HoldShort != "" && !samePavement(node.Runway, crossing.HoldShort) {
			// Kept to depart from that one, and not there yet.
			continue
		}
		if next, known := surface.FindRunway(node.Runway); known && towardTheLineOf(next, ownship) >= turnedShare {
			return true
		}
	}
	return false
}

// towardTheLineOf is how directly an aircraft is turned toward the line of a runway,
// carried on beyond both ends: 1 is straight at it, 0 along it, -1 straight away.
func towardTheLineOf(runway contract.Runway, ownship contract.AircraftState) float64 {
	here := ownship.Position()
	now := metersFromCentreline(runway, here)
	look := math.Min(turnedMeters, now)
	if look == 0 {
		return 0
	}
	ahead := here.Destination(ownship.HeadingDeg, look/geo.MetersPerNauticalMile)
	return (now - metersFromCentreline(runway, ahead)) / look
}
