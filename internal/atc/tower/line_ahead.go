package tower

import (
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// aheadInLine is another aircraft this departure has to follow to the runway,
// whether or not it has called this position: just ahead of it (queuedBehind), or
// anywhere on its way to the hold line.
//
// To one with its back to the runway, whoever is nearer the runway is behind it. It
// follows only who is off its nose or on its way.
func aheadInLine(surface contract.Surface, on pavement, input contract.Input) (contract.Track, bool) {
	if backToTheRunway(on, input.World.Ownship) {
		if track, ahead := offItsNose(on, input); ahead {
			return track, true
		}
		if way := wayToTheLine(surface, on, input.World.Ownship); way != nil {
			return onTheWay(way, on, input)
		}
		input = withoutThoseBehind(input)
	}
	if track, queued := queuedBehind(on, inThisLine(surface, on, input)); queued {
		return track, true
	}
	return onTheWay(wayToTheLine(surface, on, input.World.Ownship), on, input)
}

// notAtTheLineYet is a departure too far away to be the next to go, whoever is
// ahead of it now: others can still join in front. One at a hold line for its runway
// is there, however far from the runway that line is.
func notAtTheLineYet(surface contract.Surface, on pavement, ownship contract.AircraftState) bool {
	if stillOnItsWay(on, ownship) {
		return true
	}
	meters, measurable := metersFromRunway(on.runway, ownship)
	if !measurable || meters <= heldShortMeters {
		return false
	}
	_, atLine := entryOf(surface, on, ownship.Position())
	return !atLine
}

// stuckBehind is an aircraft standing in the way of this one, which has stopped
// behind it short of the runway. Where the field's diagram shows the way to the hold
// line, only one on it counts, and one at the next entry only where this one has to
// pass it.
func stuckBehind(surface contract.Surface, on pavement, input contract.Input) (contract.Track, bool) {
	ownship := input.World.Ownship
	meters, measurable := metersFromRunway(on.runway, ownship)
	if !measurable || !ownship.OnGround || ownship.GroundspeedKts > stoppedKts || meters <= onTheRunwayMeters {
		return contract.Track{}, false
	}
	standing := make([]contract.Track, 0, len(input.World.Tracks))
	for _, track := range input.World.Tracks {
		if track.Motion == contract.MotionStopped {
			standing = append(standing, track)
		}
	}
	input.World.Tracks = standing
	if backToTheRunway(on, ownship) {
		if track, ahead := offItsNose(on, input); ahead {
			return track, true
		}
		input = withoutThoseBehind(input)
	}
	if way := wayToTheLine(surface, on, ownship); way != nil {
		if track, ahead := onTheWay(way, on, input); ahead {
			return track, true
		}
		return inTheWayOut(surface, on, input)
	}
	return queuedBehind(on, inThisLine(surface, on, input))
}

// backToTheRunway reports an aircraft facing away from the runway. Its taxi took it over
// the runway, and it still has to go round to where it departs from.
func backToTheRunway(on pavement, ownship contract.AircraftState) bool {
	_, side, measured := besideRunway(on, ownship.Position())
	_, heading, known := departureEnd(on)
	if !measured || !known {
		return false
	}
	away := heading + 90
	if side < 0 {
		away = heading - 90
	}
	return angleBetween(ownship.HeadingDeg, math.Mod(away+360, 360)) <= 90-besideDeg
}

// offItsNose is an aircraft stopped just in front of one with its back to the runway,
// which cannot move until that one does. Anybody on the pavement is occupant's to find.
func offItsNose(on pavement, input contract.Input) (contract.Track, bool) {
	ownship := input.World.Ownship
	for _, track := range input.World.Tracks {
		meters, measurable := metersFromRunway(on.runway, stateAt(track.Position()))
		if track.OnGround && track.Motion == contract.MotionStopped && nextInLine(ownship, ownship.HeadingDeg, track) &&
			measurable && meters > halfWidthMeters(on.runway) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// withoutThoseBehind leaves out whoever is just behind the tail of this aircraft.
func withoutThoseBehind(input contract.Input) contract.Input {
	ownship := input.World.Ownship
	kept := make([]contract.Track, 0, len(input.World.Tracks))
	for _, track := range input.World.Tracks {
		if !nextInLine(ownship, math.Mod(ownship.HeadingDeg+180, 360), track) {
			kept = append(kept, track)
		}
	}
	input.World.Tracks = kept
	return input
}

// nextInLine reports an aircraft just off this one on a heading, nose to tail with it.
func nextInLine(ownship contract.AircraftState, heading float64, track contract.Track) bool {
	here, at := ownship.Position(), track.Position()
	end := here.Destination(heading, noseToTailMeters/geo.MetersPerNauticalMile)
	return here.SurfaceMeters(at) > onTaxiwayMeters && at.MetersFromSegment(here, end) <= onTaxiwayMeters
}

// noseToTailMeters is how far in front of an aircraft one stopped nose to tail with it
// can be, centre to centre: two airliners and the gap between them.
const noseToTailMeters = 80.0

// onTheWay is an aircraft on the ground on this way, and not going back along it. One
// closer than onTaxiwayMeters is beside this one, not ahead of it: each would be on the
// way of the other.
func onTheWay(way []taxiSegment, on pavement, input contract.Input) (contract.Track, bool) {
	here := input.World.Ownship.Position()
	for _, track := range input.World.Tracks {
		at := track.Position()
		if !track.OnGround || rolling(track) || here.SurfaceMeters(at) <= onTaxiwayMeters {
			continue
		}
		if meters, measurable := metersFromRunway(on.runway, stateAt(at)); !measurable || meters <= halfWidthMeters(on.runway) {
			// On the pavement, which occupant looks for.
			continue
		}
		for _, segment := range way {
			if at.MetersFromSegment(segment.from, segment.to) > onTaxiwayMeters {
				continue
			}
			if track.Motion == contract.MotionMoving &&
				angleBetween(track.GroundTrackDeg, segment.from.BearingTo(segment.to)) > 90 {
				continue
			}
			return track, true
		}
	}
	return contract.Track{}, false
}

// wayToTheLine is the taxiway in front of an aircraft, as far as the nearest hold
// line for its runway. Nil where the field's diagram does not show one within
// lineMeters of taxiing: it is then not known who is on the way.
func wayToTheLine(surface contract.Surface, on pavement, ownship contract.AircraftState) []taxiSegment {
	if meters, measurable := metersFromRunway(on.runway, ownship); !measurable || meters > lineMeters {
		return nil
	}
	return wayToAnyLine(surface, on, ownship)
}

// wayToAnyLine is the same however far from the runway the aircraft is: where a taxiway
// goes round the end of a runway, the line to cross at can be farther from it than any
// line a departure waits at.
func wayToAnyLine(surface contract.Surface, on pavement, ownship contract.AircraftState) []taxiSegment {
	nodes, next := taxiways(surface)
	here := ownship.Position()
	meters, before, done := map[string]float64{}, map[string]string{}, map[string]bool{}
	starts := taxiwayAhead(surface, nodes, ownship)
	for _, id := range starts {
		node := nodes[id]
		meters[id] = here.SurfaceMeters(node.Position())
	}
	for {
		at, best := nearestLeft(meters, done)
		if at == "" || best > lineMeters {
			return nil
		}
		done[at] = true
		node := nodes[at]
		from := node.Position()
		if holdsFor(node, on.runway) {
			return wayBack(nodes, before, here, at)
		}
		if node.Kind == contract.SurfaceRunwayHold {
			// Beyond it is another runway.
			continue
		}
		first := slices.Contains(starts, at) && before[at] == ""
		for _, to := range next[at] {
			neighbour := nodes[to]
			there := neighbour.Position()
			if first && angleBetween(ownship.HeadingDeg, from.BearingTo(there)) > sharpestTurnDeg {
				// Back past this aircraft, where the ones behind it are.
				continue
			}
			so := best + from.SurfaceMeters(there)
			if known, seen := meters[to]; !seen || so < known {
				meters[to], before[to] = so, at
			}
		}
	}
}

// nearestLeft is the nearest place not yet looked at, by its name where two are as
// near.
func nearestLeft(meters map[string]float64, done map[string]bool) (string, float64) {
	at, best := "", math.Inf(1)
	for id, so := range meters {
		if !done[id] && (so < best || (so == best && id < at)) {
			at, best = id, so
		}
	}
	return at, best
}

// wayBack is the way from an aircraft to the place found.
func wayBack(nodes map[string]contract.SurfaceNode, before map[string]string, here geo.Point, at string) []taxiSegment {
	var way []taxiSegment
	for {
		node := nodes[at]
		from, more := before[at]
		if !more {
			return append(way, taxiSegment{from: here, to: node.Position()})
		}
		previous := nodes[from]
		way = append(way, taxiSegment{from: previous.Position(), to: node.Position()})
		at = from
	}
}

// taxiwayAhead is the end, or ends, of the taxiway an aircraft is on that it is
// facing.
func taxiwayAhead(surface contract.Surface, nodes map[string]contract.SurfaceNode, ownship contract.AircraftState) []string {
	here := ownship.Position()
	nearest, found := contract.SurfaceEdge{}, false
	nearestMeters := onTaxiwayMeters
	for _, edge := range surface.Edges {
		from, to := nodes[edge.From], nodes[edge.To]
		meters := here.MetersFromSegment(from.Position(), to.Position())
		if edge.OnRunway || meters > nearestMeters || (found && meters == nearestMeters) {
			continue
		}
		nearest, nearestMeters, found = edge, meters, true
	}
	if !found {
		return nil
	}
	var ends []string
	for _, id := range []string{nearest.From, nearest.To} {
		if id == nearest.From && nearest.OneWay {
			continue
		}
		node := nodes[id]
		if angleBetween(ownship.HeadingDeg, here.BearingTo(node.Position())) <= 90 {
			ends = append(ends, id)
		}
	}
	return ends
}

// sharpestTurnDeg is the sharpest turn from one taxiway onto the next.
const sharpestTurnDeg = 120.0
