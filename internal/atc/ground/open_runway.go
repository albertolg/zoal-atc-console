package ground

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A route onto a runway that nothing stops an aircraft short of.
//
// The hold shorts of a route are the hold lines on it (crossingLines), so a way onto a
// runway with no line on it has none, and neither has the ground between an aircraft
// and the charted place its route begins at. So every route is held against the
// runways themselves. One that goes inside a runway's hold lines, or onto its
// pavement, without stopping at one of its lines first is not a route (route).

const (
	// insideLineMeters is how far inside the nearest of a runway's hold lines a route
	// is before it is in the area they protect.
	insideLineMeters = 3.0
	// farthestLineMeters is the farthest from a runway's centreline a hold line stands
	// that marks the area beside it: 107.5 m is the most ICAO Annex 14 table 3-2 asks.
	// A runway whose nearest line is farther out is known by its pavement alone.
	farthestLineMeters = 110.0
	// mostOpenWays is how many ways onto a runway one route is planned again without.
	mostOpenWays = 24
)

// stopMeters is how much farther a taxi may go not to stop at a runway's hold line. A
// stop is a call to Tower, a wait and a call back: at least a minute, in which an
// aircraft taxis this far. Without it a way past the end of a runway, over no
// pavement but through its hold lines, was taken to save fifty metres.
const stopMeters = 400.0

// stopsOf is every step from a runway's hold line that comes nearer to that runway than
// the line is: over it, or round its end inside its lines. A step away from it, coming
// off, is not one.
func (d *diagram) stopsOf() map[[2]string]bool {
	stops := map[[2]string]bool{}
	for _, line := range d.surface.Nodes {
		if line.Kind != contract.SurfaceRunwayHold {
			continue
		}
		runway, charted := d.surface.FindRunway(line.Runway)
		if !charted || len(runway.Ends) != 2 {
			continue
		}
		start, end, at := runway.Ends[0].Position(), runway.Ends[1].Position(), line.Position()
		stands := at.MetersFromSegment(start, end)
		for _, edge := range d.out[line.ID] {
			to := d.placeOf(edge.To)
			nearest := min(to.MetersFromSegment(start, end), start.MetersFromSegment(at, to), end.MetersFromSegment(at, to))
			if nearest < stands-insideLineMeters || d.edgeCrossings(edge) > 0 {
				stops[[2]string{edge.From, edge.To}] = true
			}
		}
	}
	return stops
}

// strip is a runway as a rectangle: how far down it and to the side of it a place is.
type strip struct {
	runway        contract.Runway
	origin        geo.Point
	along, across float64
	length        float64
	// pavement is half its width, and lines how far from its centreline the nearest
	// of its hold lines is, less insideLineMeters.
	pavement, lines float64
}

// stripsOf is every runway of the field with two ends.
func stripsOf(surface contract.Surface) []strip {
	var out []strip
	for _, runway := range surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		at := strip{runway: runway, origin: runway.Ends[0].Position(), pavement: runway.WidthFt * 0.3048 / 2}
		east, north := at.origin.OffsetMeters(runway.Ends[1].Position())
		at.length = math.Hypot(east, north)
		if at.length == 0 {
			continue
		}
		at.along, at.across = east/at.length, north/at.length
		if at.pavement <= 0 {
			at.pavement = 22.5
		}
		at.lines = math.Inf(1)
		for _, node := range surface.Nodes {
			if node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway) {
				_, side := at.frame(node.Position())
				at.lines = math.Min(at.lines, math.Abs(side)-insideLineMeters)
			}
		}
		if at.lines < at.pavement || at.lines > farthestLineMeters {
			at.lines = at.pavement
		}
		out = append(out, at)
	}
	return out
}

func (s *strip) frame(at geo.Point) (down, side float64) {
	east, north := s.origin.OffsetMeters(at)
	return east*s.along + north*s.across, east*s.across - north*s.along
}

// meets reports a straight line that comes within so far of the centreline, between
// the runway's ends.
func (s *strip) meets(from, to geo.Point, within float64) bool {
	down, side := s.frame(from)
	toDown, toSide := s.frame(to)
	enter, leave := 0.0, 1.0
	clip := func(start, change, low, high float64) bool {
		if change == 0 {
			return start >= low && start <= high
		}
		first, last := (low-start)/change, (high-start)/change
		enter, leave = math.Max(enter, math.Min(first, last)), math.Min(leave, math.Max(first, last))
		return enter <= leave
	}
	return clip(down, toDown-down, 0, s.length) && clip(side, toSide-side, -within, within)
}

// openEntry is the first leg of a route that goes onto a runway, or inside its hold
// lines, with none of its lines to stop at first. The leg is counted by the place it
// ends at: 0 is the way from the aircraft to where the route begins.
//
// An aircraft inside the lines already may leave the way it likes, but goes over the
// pavement from there only past a line. One on the pavement is coming off it.
func (d *diagram) openEntry(from geo.Point, path []string, arrival contract.SurfaceNode) (int, bool) {
	if len(path) == 0 {
		return 0, false
	}
	places := make([]geo.Point, 0, len(path)+1)
	if from.Usable() {
		places = append(places, from)
	} else {
		places = append(places, d.placeOf(path[0]))
	}
	for _, id := range path {
		places = append(places, d.placeOf(id))
	}
	lines := d.crossingLines(path, arrival)
	first := len(path)
	for _, runway := range d.strips {
		if leg := d.openOnto(runway, places, path, lines); leg < first {
			first = leg
		}
	}
	return first, first < len(path)
}

func (d *diagram) placeOf(id string) geo.Point {
	node := d.nodes[id]
	return node.Position()
}

// openOnto is openEntry for one runway, or the length of the path where there is none.
func (d *diagram) openOnto(runway strip, places []geo.Point, path []string, lines []contract.SurfaceNode) int {
	held := map[string]bool{}
	for _, line := range lines {
		if runway.runway.Designates(line.Runway) {
			held[line.ID] = true
		}
	}
	within := func(at geo.Point, meters float64) bool { return runway.meets(at, at, meters) }
	inside := within(places[0], runway.lines)
	leaving, stopped := inside, false
	for leg := range path {
		if leg > 0 && held[path[leg-1]] {
			stopped = true
		}
		if !runway.meets(places[leg], places[leg+1], runway.lines) {
			// Clear of it. A line passed on the way out is not one to stop at on
			// the way back.
			if inside {
				stopped = leg > 0 && held[path[leg-1]]
			}
			inside, leaving = false, false
			continue
		}
		inside = true
		switch {
		case stopped, within(places[0], runway.pavement) && leaving:
		case leaving && !runway.meets(places[leg], places[leg+1], runway.pavement):
		default:
			return leg
		}
	}
	return len(path)
}

// without is a copy of the diagram whose routes do not use one step.
func (d *diagram) without(from, to string) *diagram {
	copied := *d
	copied.closed = map[[2]string]bool{{from, to}: true}
	for step := range d.closed {
		copied.closed[step] = true
	}
	return &copied
}

// start is where a route from here begins: the nearest charted place. Where a runway
// lies between, that place is not one to begin at, and it is the end of the taxiway the
// aircraft is on, the way it points, which is on as well. Otherwise it is the nearest
// place with no runway between.
func (d *diagram) start(ownship contract.AircraftState) (at contract.SurfaceNode, on *contract.SurfaceEdge, found bool) {
	node, meters, known := d.nearest(ownship)
	if !known || meters > locatedMeters {
		return contract.SurfaceNode{}, nil, false
	}
	here := ownship.Position()
	if d.reaches(here, node) {
		return node, nil, true
	}
	if under, on := d.taxiwayUnder(ownship); on && d.reaches(here, d.nodes[under.To]) {
		return d.nodes[under.To], &under, true
	}
	at, found = d.nearestReached(here, func(contract.SurfaceNode) bool { return true })
	return at, nil, found
}

// reaches is that no runway lies between here and a place.
func (d *diagram) reaches(here geo.Point, node contract.SurfaceNode) bool {
	_, open := d.openEntry(here, []string{node.ID}, node)
	return !open
}

// nearestReached is the nearest place of a kind with no runway between, if one is near enough.
func (d *diagram) nearestReached(here geo.Point, ofKind func(contract.SurfaceNode) bool) (at contract.SurfaceNode, found bool) {
	best := locatedMeters + 1.0
	for _, other := range d.surface.Nodes {
		if away := here.SurfaceMeters(other.Position()); ofKind(other) && away < best && d.reaches(here, other) {
			at, best, found = other, away, true
		}
	}
	return at, found
}

// blockedAhead reports an aircraft to go round that stands between this one and a
// place.
func (d *diagram) blockedAhead(here geo.Point, to contract.SurfaceNode) bool {
	for _, obstacle := range d.obstacles {
		if obstacle.MetersFromSegment(here, to.Position()) <= pavementMeters {
			return true
		}
	}
	return false
}
