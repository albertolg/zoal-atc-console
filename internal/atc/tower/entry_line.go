package tower

import (
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// inThisLine is the input without the aircraft waiting at another entry to this
// runway, for one that is at the hold line of its own entry and faces the runway.
// Distance from the runway does not order those two: the other entry's line can
// be nearer the pavement and still have nothing to do with this one. The other may
// even be waiting for this one to go.
//
// Which entry an aircraft is at is known only from the field's diagram. Where that
// does not say, nobody is left out, and distance decides as before.
func inThisLine(surface contract.Surface, on pavement, input contract.Input) contract.Input {
	line, found := entryOf(surface, on, input.World.Ownship.Position())
	if !found || !facing(on, input.World.Ownship) {
		return input
	}
	kept := make([]contract.Track, 0, len(input.World.Tracks))
	for _, track := range input.World.Tracks {
		if !waitsAtAnotherEntry(surface, on, line, input.World.Ownship, track) {
			kept = append(kept, track)
		}
	}
	input.World.Tracks = kept
	return input
}

// entryOf is the hold line for this runway an aircraft is waiting at.
func entryOf(surface contract.Surface, on pavement, at geo.Point) (contract.SurfaceNode, bool) {
	line, found := holdLineNear(surface, on.runway, at)
	linePosition := line.Position()
	return line, found && linePosition.SurfaceMeters(at) <= atHoldLineMeters
}

// waitsAtAnotherEntry reports an aircraft stopped at the hold line of another entry
// than this one's, and not where this one goes.
func waitsAtAnotherEntry(surface contract.Surface, on pavement, line contract.SurfaceNode, ownship contract.AircraftState, track contract.Track) bool {
	return standsAtAnotherEntry(surface, on, line, track) && !onTheWayOut(on, ownship, track.Position())
}

// inTheWayOut is an aircraft stopped at the hold line of another entry and ahead of this
// one (queuedBehind), where it has to pass from its own. Two taxiways that meet at the
// runway have one way onto it.
func inTheWayOut(surface contract.Surface, on pavement, input contract.Input) (contract.Track, bool) {
	ownship := input.World.Ownship
	line, found := entryOf(surface, on, ownship.Position())
	if !found {
		return contract.Track{}, false
	}
	var inTheWay []contract.Track
	for _, track := range input.World.Tracks {
		if standsAtAnotherEntry(surface, on, line, track) && onTheWayOut(on, ownship, track.Position()) {
			inTheWay = append(inTheWay, track)
		}
	}
	input.World.Tracks = inTheWay
	return queuedBehind(on, input)
}

// standsAtAnotherEntry reports an aircraft stopped at a hold line on another taxiway
// than this one's. Two lines on one taxiway can be one behind the other, so they count
// as one entry.
func standsAtAnotherEntry(surface contract.Surface, on pavement, line contract.SurfaceNode, track contract.Track) bool {
	if !track.OnGround || track.Motion != contract.MotionStopped {
		return false
	}
	other, found := entryOf(surface, on, track.Position())
	return found && other.ID != line.ID && onDifferentTaxiways(surface, line, other)
}

// onDifferentTaxiways reports two hold lines on taxiways the field names, with no
// name in common.
func onDifferentTaxiways(surface contract.Surface, line, other contract.SurfaceNode) bool {
	names, others := taxiwaysAt(surface, line), taxiwaysAt(surface, other)
	for name := range names {
		if others[name] {
			return false
		}
	}
	return len(names) > 0 && len(others) > 0
}

func taxiwaysAt(surface contract.Surface, node contract.SurfaceNode) map[string]bool {
	names := map[string]bool{}
	for _, edge := range surface.Edges {
		if name := strings.ToUpper(strings.TrimSpace(edge.Taxiway)); name != "" && (edge.From == node.ID || edge.To == node.ID) {
			names[name] = true
		}
	}
	return names
}

// facing reports an aircraft turned in toward the runway, and not still taxiing
// along beside it.
func facing(on pavement, ownship contract.AircraftState) bool {
	_, side, measured := besideRunway(on, ownship.Position())
	_, heading, known := departureEnd(on)
	if !measured || !known {
		return false
	}
	toward := heading - 90
	if side < 0 {
		toward = heading + 90
	}
	return angleBetween(ownship.HeadingDeg, math.Mod(toward+360, 360)) <= 90-besideDeg
}

// onTheWayOut reports a place in front of an aircraft at its hold line: off its
// nose, on the way straight to where the runway begins, or on the way straight onto
// the runway from there. One stopped with its nose over its own hold line can be there.
func onTheWayOut(on pavement, ownship contract.AircraftState, at geo.Point) bool {
	return nearTheWayOut(on, ownship, at, onTaxiwayMeters)
}

// nearTheWayOut is the same within this many metres of it.
func nearTheWayOut(on pavement, ownship contract.AircraftState, at geo.Point, within float64) bool {
	here := ownship.Position()
	from, heading, known := departureEnd(on)
	along, _, measured := besideRunway(on, here)
	if !known || !measured {
		return true
	}
	begins := from.Position()
	for _, to := range []geo.Point{
		here.Destination(ownship.HeadingDeg, queueMeters/geo.MetersPerNauticalMile),
		begins,
		begins.Destination(heading, max(0, along)/geo.MetersPerNauticalMile),
	} {
		if at.MetersFromSegment(here, to) <= within {
			return true
		}
	}
	return false
}
