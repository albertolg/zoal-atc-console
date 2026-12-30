package tower

import (
	"encoding/json"
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An aircraft that only goes past a runway's hold line.
//
// A line can be drawn across a taxiway beside a runway, or under its approach. The
// aircraft stops there and needs Tower, but it never goes over the runway, so it is
// told to proceed past the line and not to cross. The runway is held for it meanwhile
// like for any crossing, so nobody lands over it or departs toward it. In everything
// else it is a crossing. A simulated pilot is given the same element to act on: go on
// past the line for this runway.

// pastTheLineMeters is how far beyond the last line an aircraft is all of it past.
const pastTheLineMeters = 60.0

// coordinatedPassing is the last line for the runway on a route that only goes past
// it, or nil for a crossing.
func coordinatedPassing(event contract.CoordinationEvent) *place {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.Passing == nil {
		return nil
	}
	if line := payload.Passing.point(); !line.Usable() {
		return nil
	}
	return payload.Passing
}

// passedTheLine reports such an aircraft beyond the last line on its way: farther from
// where it was cleared than that line is.
func passedTheLine(crossing Crossing, ownship contract.AircraftState) bool {
	at := ownship.Position()
	if crossing.Passing == nil || crossing.IssuedAt == nil || !at.Usable() {
		return false
	}
	from := crossing.IssuedAt.point()
	return at.SurfaceMeters(from) >= from.SurfaceMeters(crossing.Passing.point())+pastTheLineMeters
}

// inTheWayBeyond is an aircraft that this one would stop for after it was cleared: on the
// far side of the runway, or on its way past the last line where it stays on this side.
func inTheWayBeyond(surface contract.Surface, on pavement, input contract.Input, crossing Crossing) (contract.Track, bool) {
	if crossing.Passing == nil {
		return noRoomBeyond(surface, on, input)
	}
	way := wayPastTheLine(surface, on, crossing.Passing.point(), input.World.Ownship)
	for _, track := range input.World.Tracks {
		if track.OnGround && flightOf(track) != input.Flight.ID && blocksTheWay(way, track) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// blocksTheWay reports an aircraft standing on this way or coming the other way along it.
// One going the same way is followed.
func blocksTheWay(way []taxiSegment, track contract.Track) bool {
	at := track.Position()
	return slices.ContainsFunc(way, func(part taxiSegment) bool {
		return at.MetersFromSegment(part.from, part.to) <= onTaxiwayMeters &&
			(track.Motion == contract.MotionStopped || angleBetween(track.GroundTrackDeg, part.from.BearingTo(part.to)) > 90)
	})
}

// wayPastTheLine is the taxiway from the hold line an aircraft is at to the last one its
// route goes past, and as far on as it needs to have its tail over that. Empty where the
// field's diagram does not show it: it is then not known who is in the way.
func wayPastTheLine(surface contract.Surface, on pavement, last geo.Point, ownship contract.AircraftState) []taxiSegment {
	near, found := holdLineNear(surface, on.runway, ownship.Position())
	target, known := holdLineNear(surface, on.runway, last)
	if targetPosition := target.Position(); !found || !known || targetPosition.SurfaceMeters(last) > onTaxiwayMeters {
		return nil
	}
	nodes, next := taxiways(surface)
	path := shortestTaxi(nodes, next, near.ID, target.ID)
	if path == nil {
		return nil
	}
	used := map[string]bool{near.ID: true}
	if len(path) == 1 {
		// Its own line is the last. Whoever is behind it is not in its way.
		here, from := target.Position(), cameFrom(nodes, next, target, ownship)
		used[from] = true
		for _, id := range next[target.ID] {
			node := nodes[id]
			used[id] = used[id] || angleBetween(ownship.HeadingDeg, here.BearingTo(node.Position())) > sharpestTurnDeg
		}
		if from != "" && !slices.ContainsFunc(next[target.ID], func(id string) bool { return !used[id] }) {
			// Its nose is turned from every other way, so it may be past the line, and the
			// way it seems to come from may be the one it goes.
			used[from] = false
		}
	}
	var way []taxiSegment
	for i := 1; i < len(path); i++ {
		used[path[i]] = true
		from, to := nodes[path[i-1]], nodes[path[i]]
		way = append(way, taxiSegment{from: from.Position(), to: to.Position()})
	}
	return append(way, onwards(on.runway, nodes, next, used, target.ID)...)
}

// cameFrom is the place next to a hold line that an aircraft short of it taxis over to reach
// it. The way it faces does not tell: one pushed back near the line faces anywhere. Empty
// where that is not known: for one at the line itself, or on a taxiway that leads to it and
// facing away, which may be past it.
func cameFrom(nodes map[string]contract.SurfaceNode, next map[string][]string, line contract.SurfaceNode, ownship contract.AircraftState) string {
	at, here := ownship.Position(), line.Position()
	if at.SurfaceMeters(here) <= onTaxiwayMeters {
		return ""
	}
	from, meters := "", onTaxiwayMeters
	for _, id := range next[line.ID] {
		node := nodes[id]
		if off := at.MetersFromSegment(here, node.Position()); off <= meters {
			from, meters = id, off
		}
	}
	if from != "" {
		if angleBetween(ownship.HeadingDeg, here.BearingTo(at)) < 90 {
			return ""
		}
		return from
	}
	nearest, meters := "", math.Inf(1)
	for id, node := range nodes {
		if so := at.SurfaceMeters(node.Position()); id != line.ID && (so < meters || so == meters && id < nearest) {
			nearest, meters = id, so
		}
	}
	path := shortestTaxi(nodes, next, nearest, line.ID)
	if len(path) < 2 {
		return ""
	}
	return path[len(path)-2]
}

// shortestTaxi is the places on the shortest taxi between two of them, both included, or
// nil where it is longer than farLineMeters.
func shortestTaxi(nodes map[string]contract.SurfaceNode, next map[string][]string, from, to string) []string {
	meters, before, done := map[string]float64{from: 0}, map[string]string{}, map[string]bool{}
	for {
		at, best := nearestLeft(meters, done)
		if at == "" || best > farLineMeters {
			return nil
		}
		if at == to {
			path := []string{at}
			for at != from {
				at = before[at]
				path = append(path, at)
			}
			slices.Reverse(path)
			return path
		}
		done[at] = true
		node := nodes[at]
		here := node.Position()
		for _, id := range next[at] {
			neighbour := nodes[id]
			so := best + here.SurfaceMeters(neighbour.Position())
			if known, seen := meters[id]; !seen || so < known {
				meters[id], before[id] = so, at
			}
		}
	}
}
