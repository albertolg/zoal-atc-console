package ground

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// diagram indexes one airport surface for the two questions Ground asks of it:
// where is this aircraft standing, and how does it get from there to the place
// it asked for. It is rebuilt per turn rather than cached: a field has a few
// hundred nodes, and a stale copy is not worth the saving.
type diagram struct {
	surface contract.Surface
	nodes   map[string]contract.SurfaceNode
	out     map[string][]contract.SurfaceEdge
	// obstacles are aircraft standing where they are not going to move from,
	// which no route may pass (avoiding).
	obstacles []geo.Point
	// refused is pavement other flights hold, by its place, which no route may go
	// over against them (goingRound).
	refused map[string][]contract.SurfaceZone
	// against is the segments, from and to, that go against the direction a
	// taxiway is preferred in (directed).
	against map[[2]string]bool
	// closed is steps no route may take, because they go onto a runway with no
	// hold line before it (openEntry).
	closed map[[2]string]bool
	// strips is the field's runways as the ground they cover (openEntry).
	strips []strip
	// stops is the steps from a runway's hold line toward that runway (stopsOf).
	stops map[[2]string]bool
	// noseGearAhead is how far ahead of where it reports itself a type's nose
	// gear is, in metres (contract.AircraftSize): what stands on a stand's
	// point. Nil where no sizes are published, which is 0 for every type.
	noseGearAhead func(designator string) float64
}

// noseGearMeters is how far back from a stand's point an aircraft of a type
// parked on it reports itself.
func (d *diagram) noseGearMeters(designator string) float64 {
	if d.noseGearAhead == nil {
		return 0
	}
	return d.noseGearAhead(designator)
}

// avoiding is a copy of the diagram whose routes keep off the pavement some
// aircraft are standing on.
func (d *diagram) avoiding(obstacles []geo.Point) *diagram {
	copied := *d
	copied.obstacles = append(append([]geo.Point{}, d.obstacles...), obstacles...)
	return &copied
}

// obstructed reports a segment some obstacle is standing on, or at the end of.
// An obstacle behind the start does not count: two aircraft nose to nose are a
// few dozen metres apart, so every way out of the place one starts from would
// otherwise run through the other.
func (d *diagram) obstructed(from, to string) bool {
	a, b := d.nodes[from], d.nodes[to]
	for _, obstacle := range d.obstacles {
		position := b.Position()
		if position.SurfaceMeters(obstacle) <= pavementMeters {
			return true
		}
		if metersToSegment(obstacle.LatitudeDeg, obstacle.LongitudeDeg, a, b) > pavementMeters {
			continue
		}
		from := a.Position()
		east, north := from.OffsetMeters(b.Position())
		toEast, toNorth := from.OffsetMeters(obstacle)
		if east*toEast+north*toNorth > 0 {
			return true
		}
	}
	return false
}

func newDiagram(surface contract.Surface) *diagram {
	d := &diagram{
		surface: surface,
		strips:  stripsOf(surface),
		nodes:   make(map[string]contract.SurfaceNode, len(surface.Nodes)),
		out:     make(map[string][]contract.SurfaceEdge, len(surface.Nodes)),
	}
	for _, node := range surface.Nodes {
		d.nodes[node.ID] = node
	}
	for _, edge := range surface.Edges {
		d.out[edge.From] = append(d.out[edge.From], edge)
		if !edge.OneWay {
			d.out[edge.To] = append(d.out[edge.To], contract.SurfaceEdge{
				From: edge.To, To: edge.From, Taxiway: edge.Taxiway, OnRunway: edge.OnRunway,
			})
		}
	}
	d.stops = d.stopsOf()
	return d
}

// nearest is the charted place closest to the aircraft's own reported position,
// and how far away it is.
func (d *diagram) nearest(position contract.AircraftState) (contract.SurfaceNode, float64, bool) {
	at := position.Position()
	if !at.Usable() {
		return contract.SurfaceNode{}, 0, false
	}
	best, bestMeters, found := contract.SurfaceNode{}, math.MaxFloat64, false
	for _, node := range d.surface.Nodes {
		meters := at.SurfaceMeters(node.Position())
		if meters < bestMeters {
			best, bestMeters, found = node, meters, true
		}
	}
	return best, bestMeters, found
}

// target is a destination resolved onto this field: how it will be spoken, and
// every place on the diagram that would satisfy it.
type target struct {
	place      place
	candidates []contract.SurfaceNode
	// fromThreshold is how far each candidate hold lies from the departure
	// threshold, in metres, for a runway named by one end. Empty otherwise.
	fromThreshold []float64
}

// destination turns what the pilot asked for into places on this field, best
// candidate first. A runway named by one end means the end an aircraft would
// depart from, so the hold points nearest that threshold are preferred.
func (d *diagram) destination(spoken string) (target, bool) {
	spoken = strings.TrimSpace(spoken)
	if spoken == "" {
		return target{}, false
	}
	runwayPart, at := splitIntersection(spoken)
	if stands, found := d.standsLettered(spoken); found {
		// A runway is written number first and a concourse gate letter first,
		// so "foxtrot 9" that a published stand answers to is that stand, not
		// runway 9R.
		return target{place: place{Label: stands[0].Name}, candidates: stands}, true
	}
	if runway, found := d.surface.FindRunway(runwayPart); found && !namesParking(spoken) {
		holds := d.holdsFor(runway, runwayPart)
		if at != "" {
			// An intersection departure the pilot asked for: only the holds on
			// that taxiway.
			holds = d.onTaxiway(holds, at)
		}
		if len(holds) == 0 {
			// Nothing holds short of this runway, so Ground cannot taxi anybody
			// to it.
			return target{}, false
		}
		var lengths []float64
		if end, named := namedEnd(runway, runwayPart); named {
			for _, hold := range holds {
				endPosition := end.Position()
				lengths = append(lengths, endPosition.SurfaceMeters(hold.Position()))
			}
		}
		return target{
			place:         place{Label: runwayLabel(runway, runwayPart), Runway: true, At: at},
			candidates:    holds,
			fromThreshold: lengths,
		}, true
	}
	wanted := normalizeParking(spoken)
	if wanted == "" {
		return target{}, false
	}
	var candidates []contract.SurfaceNode
	for _, node := range d.surface.Nodes {
		if node.Kind == contract.SurfaceParking && normalizeParking(node.Name) == wanted {
			candidates = append(candidates, node)
		}
	}
	if len(candidates) == 0 {
		return target{}, false
	}
	return target{place: place{Label: candidates[0].Name}, candidates: candidates}, true
}

// holdsFor lists the holding positions protecting a runway, nearest the named
// departure threshold first.
func (d *diagram) holdsFor(runway contract.Runway, spoken string) []contract.SurfaceNode {
	var holds []contract.SurfaceNode
	for _, node := range d.surface.Nodes {
		if node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway) {
			holds = append(holds, node)
		}
	}
	end, named := namedEnd(runway, spoken)
	if !named {
		return holds
	}
	sort.SliceStable(holds, func(i, j int) bool {
		endPosition := end.Position()
		return endPosition.SurfaceMeters(holds[i].Position()) <
			endPosition.SurfaceMeters(holds[j].Position())
	})
	return holds
}

// named finds any charted place by the name a pilot used, for the times Ground
// has to take their word for where they are.
func (d *diagram) named(spoken string) (contract.SurfaceNode, bool) {
	if resolved, ok := d.destination(spoken); ok && len(resolved.candidates) > 0 {
		return resolved.candidates[0], true
	}
	wanted := normalizeParking(spoken)
	if wanted == "" {
		return contract.SurfaceNode{}, false
	}
	for _, node := range d.surface.Nodes {
		if normalizeParking(node.Name) == wanted {
			return node, true
		}
	}
	return contract.SurfaceNode{}, false
}

// taxiwayBetween names the segment joining two adjacent places on a route.
func (d *diagram) taxiwayBetween(from, to string) (string, bool) {
	for _, edge := range d.out[from] {
		if edge.To == to {
			return edge.Taxiway, true
		}
	}
	return "", false
}

// route is the best taxi from one place to one of the candidates: the fewest
// runway crossings, then the shortest distance. Distance is metres and not
// segments, because a straight taxiway may be drawn in many short pieces.
//
// For a runway, a departure is full length unless the pilot asked for an
// intersection. The holds within fullLengthSlackMeters of the one nearest the
// threshold are the full-length entries, and only among those does the fewest
// crossings win. Every crossing is a separate clearance (FAA JO 7110.65 3-7-2)
// and an incursion exposure (AC 150/5300-13B).
//
// The search runs in passes: on taxiways leaving the way the aircraft points,
// on taxiways leaving in any direction, then the same two with runway pavement
// allowed. An airliner cannot readily turn round on a taxiway, so a first leg
// more than reverseDeg from the heading is second choice. A runway is Tower's,
// and distance alone would often send an aircraft along the active one, so it
// comes last.
//
// A pass that reaches only holds further down than the full-length entries goes
// on to the next, because the holds ahead of an aircraft may all be at the far
// end of the runway. Its answer is used only if no pass reaches a full-length
// entry. It is not used where aircraft stand in the way (avoiding).
//
// A route that goes onto a runway with no hold line of it to stop at first is planned
// again without that way, and is none where there is no other (openEntry).
func (d *diagram) route(from string, facing facing, candidates []contract.SurfaceNode, fromThreshold []float64) ([]contract.SurfaceEdge, contract.SurfaceNode, bool) {
	for range mostOpenWays {
		path, arrival, found := d.routeAnyWay(from, facing, candidates, fromThreshold)
		if !found {
			break
		}
		leg, open := d.openEntry(facing.at, nodeIDs(from, path), arrival)
		if !open {
			path, arrival = d.sparingLines(from, facing, candidates, fromThreshold, path, arrival)
			return path, arrival, true
		}
		if leg == 0 {
			break
		}
		d = d.without(path[leg-1].From, path[leg-1].To)
	}
	return nil, contract.SurfaceNode{}, false
}

// routeAnyWay is route, whatever it goes over.
func (d *diagram) routeAnyWay(from string, facing facing, candidates []contract.SurfaceNode, fromThreshold []float64) ([]contract.SurfaceEdge, contract.SurfaceNode, bool) {
	fullLength := math.Inf(1)
	for _, length := range fromThreshold {
		fullLength = math.Min(fullLength, length+fullLengthSlackMeters)
	}
	var fallback []contract.SurfaceEdge
	var fallbackTo contract.SurfaceNode
	fellBack := false
	for _, avoidRunways := range []bool{true, false} {
		if !avoidRunways && d.roundTraffic() {
			// A route round traffic is a taxiway route or none: an aircraft
			// that cannot be taxied round on taxiways waits where it is, rather
			// than being sent along a runway in use.
			break
		}
		for _, ahead := range []bool{facing.known, false} {
			if path, candidate, found := d.routeOnce(from, facing, ahead, avoidRunways, candidates, fromThreshold); found {
				if lengthOf(candidate, candidates, fromThreshold) <= fullLength {
					return path, candidate, true
				}
				if !fellBack {
					fallback, fallbackTo, fellBack = path, candidate, true
				}
			}
			if !facing.known {
				break
			}
		}
	}
	if d.roundTraffic() && fellBack {
		// Traffic is in the way of the full-length entries. An aircraft waits for it
		// rather than being sent to an entry further down, or to the far end.
		return nil, contract.SurfaceNode{}, false
	}
	return fallback, fallbackTo, fellBack
}

// lengthOf is how far a candidate hold lies from the departure threshold, 0
// where that is not known.
func lengthOf(candidate contract.SurfaceNode, candidates []contract.SurfaceNode, fromThreshold []float64) float64 {
	for i, c := range candidates {
		if c.ID == candidate.ID && i < len(fromThreshold) {
			return fromThreshold[i]
		}
	}
	return 0
}

// reverseDeg is how far from the aircraft's heading a first leg may point and
// still be a turn rather than a reversal: anything behind the wing.
const reverseDeg = 90

// facing is which way an aircraft points, where that decides how a route may
// start. Unknown for an aircraft at a parking position, which is pushed back
// and turned before it taxis, and for one with no usable position.
type facing struct {
	known      bool
	at         geo.Point
	headingDeg float64
	// withinDeg is how far from the heading a first leg may point, reverseDeg where
	// it is not set.
	withinDeg float64
}

// facingOf is the direction a route from this node has to leave in.
func facingOf(ownship contract.AircraftState, origin contract.SurfaceNode) facing {
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() || origin.Kind == contract.SurfaceParking {
		return facing{}
	}
	return facing{known: true, at: ownship.Position(), headingDeg: ownship.HeadingDeg}
}

// leaves reports whether a first leg toward this node goes the way the
// aircraft points.
func (f *facing) leaves(toward contract.SurfaceNode) bool {
	if !f.known {
		return true
	}
	if f.at.SurfaceMeters(toward.Position()) < 1 {
		return true
	}
	within := f.withinDeg
	if within == 0 {
		within = reverseDeg
	}
	return headingDifference(f.at.BearingTo(toward.Position()), f.headingDeg) <= within
}

func (d *diagram) routeOnce(from string, facing facing, ahead, avoidRunways bool, candidates []contract.SurfaceNode, fromThreshold []float64) ([]contract.SurfaceEdge, contract.SurfaceNode, bool) {
	type option struct {
		path      []contract.SurfaceEdge
		candidate contract.SurfaceNode
		crossings int
		length    float64
		taxiM     float64
	}
	var options []option
	for i, candidate := range candidates {
		// Already there is an option like any other: an aircraft holding short
		// at an intersection is not at a full-length entry.
		var path []contract.SurfaceEdge
		found := candidate.ID == from
		if !found {
			path, found = d.shortest(from, candidate.ID, avoidRunways, facing, ahead)
		}
		if !found {
			continue
		}
		length := float64(i)
		if i < len(fromThreshold) {
			length = fromThreshold[i]
		}
		options = append(options, option{path, candidate, d.crossings(path), length, d.pathMeters(from, path)})
	}
	if len(options) == 0 {
		return nil, contract.SurfaceNode{}, false
	}
	best := options[0]
	for _, option := range options[1:] {
		if len(fromThreshold) > 0 && option.length > options[0].length+fullLengthSlackMeters {
			// Further down the runway than a full-length entry, which is not
			// given unasked.
			break
		}
		if option.crossings < best.crossings ||
			(option.crossings == best.crossings && option.taxiM < best.taxiM-1) {
			best = option
		}
	}
	return best.path, best.candidate, true
}

// weigh is how far a segment counts as: longer than it is where it goes against
// the taxiway's preferred direction, and by stopMeters where an aircraft first has to
// stop at a runway's hold line.
func (d *diagram) weigh(edge contract.SurfaceEdge, meters float64) float64 {
	step := [2]string{edge.From, edge.To}
	if d.against[step] {
		meters *= againstFactor
	}
	if d.stops[step] {
		meters += stopMeters
	}
	return meters
}

// pathMeters is how far a route counts as to taxi (weigh).
func (d *diagram) pathMeters(from string, path []contract.SurfaceEdge) float64 {
	total := 0.0
	at, known := d.nodes[from]
	if !known {
		return 0
	}
	for _, edge := range path {
		next := d.nodes[edge.To]
		position := at.Position()
		total += d.weigh(edge, position.SurfaceMeters(next.Position()))
		at = next
	}
	return total
}

// fullLengthSlackMeters is how much further from the threshold than the nearest
// entry a hold may be and still be a full-length departure: the hold lines on
// either side of one entry taxiway, and the entries a field paints together.
const fullLengthSlackMeters = 150

// splitIntersection reads "runway 15L at Kilo" as the runway and the taxiway.
func splitIntersection(spoken string) (string, string) {
	lower := strings.ToLower(spoken)
	index := strings.LastIndex(lower, " at ")
	if index < 0 {
		return spoken, ""
	}
	taxiway := taxiwayIdent(spoken[index+4:])
	if taxiway == "" {
		return spoken, ""
	}
	return strings.TrimSpace(spoken[:index]), taxiway
}

// taxiwayIdent is a taxiway as the diagram writes it: "Kilo" and "k" are K,
// "Charlie 5" is C5.
func taxiwayIdent(spoken string) string {
	var ident strings.Builder
	for token := range strings.FieldsSeq(strings.ToLower(spoken)) {
		token = strings.Trim(token, ",.")
		if strings.HasPrefix(token, "intersection") || token == "taxiway" {
			continue
		}
		if letter, spelled := contract.SpelledLetter(token); spelled {
			ident.WriteString(letter)
			continue
		}
		if digit := surfaceDigits[token]; digit != "" {
			ident.WriteString(digit)
			continue
		}
		ident.WriteString(strings.ToUpper(token))
	}
	return ident.String()
}

// onTaxiway keeps the holds a segment of this taxiway reaches.
func (d *diagram) onTaxiway(holds []contract.SurfaceNode, taxiway string) []contract.SurfaceNode {
	var kept []contract.SurfaceNode
	for _, hold := range holds {
		for _, edge := range d.out[hold.ID] {
			if strings.EqualFold(strings.TrimSpace(edge.Taxiway), taxiway) {
				kept = append(kept, hold)
				break
			}
		}
	}
	return kept
}

// crossings counts the runways a route crosses: segments whose ends lie on
// opposite sides of a runway's centreline, within its length.
func (d *diagram) crossings(path []contract.SurfaceEdge) int {
	count := 0
	for _, edge := range path {
		count += d.edgeCrossings(edge)
	}
	return count
}

func (d *diagram) edgeCrossings(edge contract.SurfaceEdge) int {
	a, foundA := d.nodes[edge.From]
	b, foundB := d.nodes[edge.To]
	if !foundA || !foundB {
		return 0
	}
	count := 0
	for _, runway := range d.surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		p, q := runway.Ends[0], runway.Ends[1]
		if segmentsCross(a.LatitudeDeg, a.LongitudeDeg, b.LatitudeDeg, b.LongitudeDeg,
			p.LatitudeDeg, p.LongitudeDeg, q.LatitudeDeg, q.LongitudeDeg) {
			count++
		}
	}
	return count
}

// segmentsCross reports that two short segments on the ground intersect.
func segmentsCross(aLat, aLon, bLat, bLon, pLat, pLon, qLat, qLon float64) bool {
	scale := math.Cos(aLat * math.Pi / 180)
	side := func(oLat, oLon, uLat, uLon, vLat, vLon float64) float64 {
		return (uLon-oLon)*scale*(vLat-oLat) - (uLat-oLat)*(vLon-oLon)*scale
	}
	d1 := side(pLat, pLon, qLat, qLon, aLat, aLon)
	d2 := side(pLat, pLon, qLat, qLon, bLat, bLon)
	d3 := side(aLat, aLon, bLat, bLon, pLat, pLon)
	d4 := side(aLat, aLon, bLat, bLon, qLat, qLon)
	return d1*d2 < 0 && d3*d4 < 0
}

// shortest is the route with the fewest runway crossings, and among those the
// shortest distance. Every crossing is a clearance and an exposure (FAA JO
// 7110.65 3-7-2), so the way round a runway is preferred at any length. Edges
// are taken in the order the diagram declares them and ties keep the first
// found, so the same field and request always produce the same route.
func (d *diagram) shortest(from, to string, avoidRunways bool, facing facing, ahead bool) ([]contract.SurfaceEdge, bool) {
	if _, known := d.nodes[from]; !known {
		return nil, false
	}
	type cost struct {
		crossings int
		meters    float64
	}
	less := func(a, b cost) bool {
		return a.crossings < b.crossings || (a.crossings == b.crossings && a.meters < b.meters-0.5)
	}
	best := map[string]cost{from: {}}
	previous := map[string]contract.SurfaceEdge{}
	done := map[string]bool{}
	// A field has few enough open nodes that a plain scan for the cheapest is
	// fast enough without a heap.
	open := []string{from}
	for len(open) > 0 {
		pick := 0
		for i := 1; i < len(open); i++ {
			if less(best[open[i]], best[open[pick]]) {
				pick = i
			}
		}
		current := open[pick]
		open = append(open[:pick], open[pick+1:]...)
		if done[current] {
			continue
		}
		done[current] = true
		if current == to {
			return unwind(previous, from, to), true
		}
		for _, edge := range d.out[current] {
			if done[edge.To] || d.closed[[2]string{edge.From, edge.To}] || (avoidRunways && edge.OnRunway) || d.obstructed(current, edge.To) ||
				d.refuses(previous[current].From, current, edge.To) {
				continue
			}
			if ahead && current == from && !facing.leaves(d.nodes[edge.To]) {
				// Behind the aircraft, which cannot turn round to taxi it.
				continue
			}
			from, to := d.nodes[current], d.nodes[edge.To]
			fromPosition := from.Position()
			next := cost{best[current].crossings + d.edgeCrossings(edge),
				best[current].meters + d.weigh(edge, fromPosition.SurfaceMeters(to.Position()))}
			if known, seen := best[edge.To]; seen && !less(next, known) {
				continue
			}
			best[edge.To] = next
			previous[edge.To] = edge
			open = append(open, edge.To)
		}
	}
	return nil, false
}

func unwind(previous map[string]contract.SurfaceEdge, from, to string) []contract.SurfaceEdge {
	var reversed []contract.SurfaceEdge
	for node := to; node != from; {
		edge, found := previous[node]
		if !found {
			return nil
		}
		reversed = append(reversed, edge)
		node = edge.From
	}
	path := make([]contract.SurfaceEdge, 0, len(reversed))
	for _, edge := range slices.Backward(reversed) {
		path = append(path, edge)
	}
	return path
}

// nodeIDs is the walk as places, which is what progressive taxi steps through.
func nodeIDs(from string, path []contract.SurfaceEdge) []string {
	ids := []string{from}
	for _, edge := range path {
		ids = append(ids, edge.To)
	}
	return ids
}

// firstCrossing is the hold line of the first runway a route meets on the way
// to somewhere else, where the aircraft stops until Tower clears it across.
func (d *diagram) firstCrossing(from string, path []contract.SurfaceEdge, destination string) (contract.SurfaceNode, bool) {
	ids := nodeIDs(from, path)
	for index, id := range ids {
		if id == from || id == destination {
			continue
		}
		node, found := d.nodes[id]
		if found && node.Kind == contract.SurfaceRunwayHold && !d.leaving(ids, index, node.Runway) &&
			!d.taxiedAlong(path[:index], node.Runway) {
			return node, true
		}
	}
	return contract.SurfaceNode{}, false
}

// taxiedAlong reports that the route has already been on this runway's pavement
// before the hold line, so the line is the way off it and not a runway ahead.
func (d *diagram) taxiedAlong(passed []contract.SurfaceEdge, runwayName string) bool {
	runway, known := d.surface.FindRunway(runwayName)
	if !known {
		return false
	}
	for _, edge := range passed {
		if edge.OnRunway && runway.Designates(edge.Taxiway) {
			return true
		}
	}
	return false
}

// routeLegs is the route as it is said: each taxiway once as it is joined,
// except that runway pavement is named by the end the aircraft taxis toward.
// Those names are listed again in alongRunways so they are said as runways:
// "14/32" would sound like a taxiway.
func (d *diagram) routeLegs(from string, path []contract.SurfaceEdge) (names, alongRunways []string) {
	at, known := d.nodes[from]
	for i := range path {
		edge := path[i]
		name := strings.TrimSpace(edge.Taxiway)
		if edge.OnRunway {
			if runway, found := d.surface.FindRunway(name); found && len(runway.Ends) == 2 && known {
				// The whole run along this runway, to see which way it goes.
				last := i
				for last+1 < len(path) && path[last+1].OnRunway && path[last+1].Taxiway == edge.Taxiway {
					last++
				}
				if end, endKnown := d.nodes[path[last].To]; endKnown {
					name = towardEnd(runway, at.Position(), end.Position())
					if len(alongRunways) == 0 || alongRunways[len(alongRunways)-1] != name {
						alongRunways = append(alongRunways, name)
					}
				}
			}
		}
		if next, found := d.nodes[edge.To]; found {
			at, known = next, true
		}
		if name == "" {
			continue
		}
		if len(names) == 0 || names[len(names)-1] != name {
			names = append(names, name)
		}
	}
	return names, alongRunways
}

// towardEnd is the runway an aircraft moving from one point to another along
// it is travelling in the direction of: from the 14 threshold toward the 32
// threshold is runway 14.
func towardEnd(runway contract.Runway, from, to geo.Point) string {
	a := geo.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
	b := geo.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg)
	if headingDifference(from.BearingTo(to), a.BearingTo(b)) <= 90 {
		return runway.Ends[0].Ident
	}
	return runway.Ends[1].Ident
}

// leaving reports that every node the route has passed so far is still inside
// the protected area of this runway: the aircraft is coming off it, and its
// hold line is behind rather than ahead.
//
// A route that goes on from the line to the pavement is not coming off it,
// however near it started, and needs the hold short.
func (d *diagram) leaving(ids []string, index int, runwayName string) bool {
	passed := ids[:index]
	if len(passed) == 0 {
		return false
	}
	runway, known := d.surface.FindRunway(runwayName)
	if !known || d.entersFrom(ids, index, runway) {
		return false
	}
	for _, id := range passed {
		node, found := d.nodes[id]
		if !found {
			return false
		}
		meters, measurable := metersFromRunway(runway, contract.AircraftState{
			LatitudeDeg: node.LatitudeDeg, LongitudeDeg: node.LongitudeDeg,
		})
		if !measurable || meters > incursionClearMeters {
			return false
		}
	}
	return true
}

// staysBeside reports a route that is never on the other side of this runway from
// where it begins, taking the runway to go on past both its ends.
func (d *diagram) staysBeside(ids []string, runway contract.Runway) bool {
	if len(runway.Ends) != 2 {
		return false
	}
	end := geo.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
	along, across := end.OffsetMeters(geo.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg))
	first := 0.0
	for i, id := range ids {
		node, found := d.nodes[id]
		if !found {
			return false
		}
		east, north := end.OffsetMeters(node.Position())
		side := east*across - north*along
		if i == 0 {
			first = side
		}
		if side*first <= 0 {
			return false
		}
	}
	return true
}

// entersFrom reports that the route goes from the hold line at index onto this
// runway's pavement: across its centreline, or to a place on it, before it
// meets another hold line for the same runway or gets clear of it. One that
// goes away first and comes back somewhere else is held where it comes back.
func (d *diagram) entersFrom(ids []string, index int, runway contract.Runway) bool {
	if len(runway.Ends) != 2 {
		return false
	}
	a := geo.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
	along, across := a.OffsetMeters(geo.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg))
	length := math.Hypot(along, across)
	if length == 0 {
		return false
	}
	along, across = along/length, across/length
	half := runway.WidthFt * 0.3048 / 2
	if half <= 0 {
		half = 22.5
	}
	// Where a place is, down the runway from its first end and to one side.
	frame := func(id string) (down, side float64, found bool) {
		node, found := d.nodes[id]
		if !found {
			return 0, 0, false
		}
		east, north := a.OffsetMeters(node.Position())
		return east*along + north*across, east*across - north*along, true
	}
	down, side, found := frame(ids[index])
	if !found {
		return false
	}
	for _, id := range ids[index+1:] {
		nextDown, nextSide, known := frame(id)
		if !known {
			return false
		}
		if math.Abs(nextSide) <= half && nextDown >= 0 && nextDown <= length {
			return true
		}
		if side*nextSide < 0 {
			// Over the extended centreline somewhere on this segment: on the
			// runway, or past the end of it.
			at := down + (nextDown-down)*side/(side-nextSide)
			return at >= 0 && at <= length
		}
		if node := d.nodes[id]; node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway) {
			return false
		}
		if math.Abs(nextSide) > incursionClearMeters {
			return false
		}
		down, side = nextDown, nextSide
	}
	return false
}

// metersFromRunway reports how close the aircraft is to a runway, measured from
// its centreline.
func metersFromRunway(runway contract.Runway, position contract.AircraftState) (float64, bool) {
	return runway.MetersFrom(position)
}

// metersFromRoute is how far an aircraft is from the route it was given, along
// the segments between its nodes. It is infinite for a route with no known
// place on it.
func (d *diagram) metersFromRoute(path []string, ownship contract.AircraftState) float64 {
	nearest, at := math.Inf(1), ownship.Position()
	for i := range path {
		from, known := d.nodes[path[i]]
		if !known {
			continue
		}
		to := from
		if i+1 < len(path) {
			if next, ok := d.nodes[path[i+1]]; ok {
				to = next
			}
		}
		meters := at.MetersFromSegment(from.Position(), to.Position())
		nearest = math.Min(nearest, meters)
	}
	return nearest
}

func namedEnd(runway contract.Runway, spoken string) (contract.RunwayEnd, bool) {
	return runway.End(spoken)
}

// runwayLabel is the runway as it will be spoken back: the end the pilot named
// when they named one, and the full pavement when they did not.
func runwayLabel(runway contract.Runway, spoken string) string {
	if end, found := namedEnd(runway, spoken); found {
		return end.Ident
	}
	return runway.Ends[0].Ident
}

// normalizeParking compares the many ways a stand is said. A pilot asking for
// "the north ramp", "North Ramp" and "north ramp please" all mean one place.
func normalizeParking(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	// A letter or digit said as a word is that letter or digit: "gate foxtrot
	// niner" is F9. Both sides are normalized, so a stand published in words
	// matches too.
	words := strings.Fields(lower)
	for i, word := range words {
		word = strings.Trim(word, ".,")
		if letter, ok := contract.SpelledLetter(word); ok {
			words[i] = strings.ToLower(letter)
		} else if digit, ok := spokenDigitValues[word]; ok {
			words[i] = digit
		}
	}
	lower = strings.Join(words, " ")
	for _, word := range []string{"gate", "stand", "parking", "ramp", "apron", "spot", "the", "please"} {
		lower = strings.ReplaceAll(lower, word, " ")
	}
	// A leading zero is not significant: "gate 8" is the stand published as
	// "Gate 08".
	var compact strings.Builder
	previous := rune(0)
	for i, char := range lower {
		if char == ' ' || char == '-' || char == '.' || char == ',' {
			continue
		}
		if char == '0' && !unicode.IsDigit(previous) && i+1 < len(lower) && unicode.IsDigit(rune(lower[i+1])) {
			continue
		}
		compact.WriteRune(char)
		previous = char
	}
	return compact.String()
}

// standsLettered is the published stands a destination names when it reads as
// a letter and then a number, and never when it says "runway".
func (d *diagram) standsLettered(spoken string) ([]contract.SurfaceNode, bool) {
	if strings.Contains(strings.ToLower(spoken), "runway") {
		return nil, false
	}
	wanted := normalizeParking(spoken)
	if wanted == "" || !unicode.IsLetter(rune(wanted[0])) || strings.IndexFunc(wanted, unicode.IsDigit) < 0 {
		return nil, false
	}
	var stands []contract.SurfaceNode
	for _, node := range d.surface.Nodes {
		if node.Kind == contract.SurfaceParking && normalizeParking(node.Name) == wanted {
			stands = append(stands, node)
		}
	}
	return stands, len(stands) > 0
}

// namesParking reports a destination that says it is a gate or a stand. Such a
// place is never a runway, whatever number is in it: "gate foxtrot 9" is not
// runway 9.
func namesParking(spoken string) bool {
	lower := strings.ToLower(spoken)
	if strings.Contains(lower, "runway") {
		return false
	}
	for _, word := range []string{"gate", "stand", "parking", "apron", "terminal"} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// flowEnd is a runway named by the end the field's traffic is moving toward.
// The diagram names a hold line by the end nearest it, but a controller names
// the runway the way the field is using it: 15R, not 33L, while the field
// departs 15L.
//
// The flow is the runway the aircraft is going to, or the one the field is
// using. A runway not within parallelFlowDeg of it keeps the name it has.
func (d *diagram) flowEnd(name, flow string) string {
	runway, known := d.surface.FindRunway(name)
	if !known || len(runway.Ends) != 2 {
		return name
	}
	flowRunway, flowKnown := d.surface.FindRunway(flow)
	if !flowKnown || len(flowRunway.Ends) != 2 {
		return name
	}
	end, named := namedEnd(flowRunway, flow)
	if !named {
		return name
	}
	heading := endHeading(flowRunway, end.Ident)
	for _, candidate := range runway.Ends {
		if headingDifference(endHeading(runway, candidate.Ident), heading) <= parallelFlowDeg {
			return candidate.Ident
		}
	}
	return name
}

// parallelFlowDeg is how far a runway may point from the flow and still be
// named by the end the flow runs down.
const parallelFlowDeg = 30

// endHeading is the direction an aircraft rolls from one end of a runway, true.
func endHeading(runway contract.Runway, ident string) float64 {
	from, to := runway.Ends[0], runway.Ends[1]
	if contract.NormalizeRunway(to.Ident) == contract.NormalizeRunway(ident) {
		from, to = to, from
	}
	return bearingBetween(
		contract.SurfaceNode{LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg},
		contract.SurfaceNode{LatitudeDeg: to.LatitudeDeg, LongitudeDeg: to.LongitudeDeg},
	)
}

func headingDifference(left, right float64) float64 {
	difference := math.Mod(math.Abs(left-right), 360)
	if difference > 180 {
		difference = 360 - difference
	}
	return difference
}

// samePavement reports whether two runway names mean the same strip. A runway
// has two names, so a pilot who reads back "hold short of runway three two" has
// correctly read back "runway one four". A nil field compares the names alone.
func samePavement(field *diagram, left, right string) bool {
	if sameRunway(left, right) {
		return true
	}
	if field == nil || contract.NormalizeRunway(left) == "" || contract.NormalizeRunway(right) == "" {
		return false
	}
	first, foundFirst := field.surface.FindRunway(left)
	second, foundSecond := field.surface.FindRunway(right)
	return foundFirst && foundSecond && first.Name() == second.Name()
}

// spokenName is the runway as this field names it, preferring the end the pilot
// used when that end exists.
func spokenName(runway contract.Runway, spoken string) string {
	if end, found := namedEnd(runway, spoken); found {
		return end.Ident
	}
	return runway.Ends[0].Ident
}
