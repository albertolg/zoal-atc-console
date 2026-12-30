package tower

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The far side of a runway an aircraft is crossing: whether it has got there,
// and whether there is room for it.
//
// A hold line can be nearer the centreline than vacatedMeters, notably that of
// an intersecting runway. Distance alone would leave an aircraft correctly
// stopped there held as still crossing, and would let others be cleared across
// behind it with nowhere to go.

const (
	// tailClearMeters is how far past the hold line an aircraft is before the
	// whole of it is: half an airliner's length. An aircraft is clear of a
	// runway when all of it is past the holding position (AIM 4-3-20).
	tailClearMeters = 20.0
	// startedMeters is how far from where it was cleared a crossing aircraft has to
	// be to have started. One waiting at its line does not move at all.
	startedMeters = 20.0
	// roomMeters is how far past the far hold line has to be free for another
	// aircraft to cross and get its tail over the line: itself past the line,
	// and the gap it stops at behind the one ahead.
	roomMeters = 85.0
	// onTaxiwayMeters is how far from a taxiway's centreline an aircraft is
	// still standing on it, rather than on a stand or a taxiway beside it.
	onTaxiwayMeters = 20.0
	// farLineMeters is the longest way across a runway from one hold line to
	// the other.
	farLineMeters = 500.0
	// comingMeters is how far from the far hold line an aircraft taxiing to it is met
	// there: about as far as it goes at 15 knots while the other is told to cross and
	// goes over the runway.
	comingMeters = 300.0
	// comingDeg is how nearly it has to be going toward the line. The turn off a
	// parallel is most of a right angle.
	comingDeg = 60.0
	// turningOffKts is faster than an aircraft turns off a runway at a right angle.
	// One still rolling out faster goes on past.
	turningOffKts = 30.0
	// adjacentHoldMeters is how far from an aircraft at the crossing the hold
	// line of an intersecting departure runway can be for the crossing to end
	// there. Most of that distance is the runway itself.
	adjacentHoldMeters = 400.0
	// atHoldLineMeters is how far from a hold line an aircraft stopped at it can
	// be, measured to its centre.
	atHoldLineMeters = 60.0
)

// sideOf is which side of the runway's centreline a place is on, -1 or 1, and
// 0 where the runway cannot say.
func sideOf(runway contract.Runway, at geo.Point) int {
	if len(runway.Ends) != 2 || !at.Usable() {
		return 0
	}
	from := runway.Ends[0].Position()
	east, north := from.OffsetMeters(runway.Ends[1].Position())
	x, y := from.OffsetMeters(at)
	switch cross := x*north - y*east; {
	case cross > 0:
		return 1
	case cross < 0:
		return -1
	default:
		return 0
	}
}

// overTheRunway reports a crossing aircraft on the other side of the runway
// from where it was cleared. False where the side it was cleared from is not
// recorded.
func overTheRunway(crossing Crossing, runway contract.Runway, ownship contract.AircraftState) bool {
	side := sideOf(runway, ownship.Position())
	return crossing.IssuedSide != 0 && side != 0 && side != crossing.IssuedSide
}

// pastTheEnd reports a place beyond either end of the runway, not beside it.
func pastTheEnd(runway contract.Runway, ownship contract.AircraftState) bool {
	at := ownship.Position()
	if len(runway.Ends) != 2 || !at.Usable() {
		return false
	}
	from := runway.Ends[0].Position()
	east, north := from.OffsetMeters(runway.Ends[1].Position())
	x, y := from.OffsetMeters(at)
	along := x*east + y*north
	return along < 0 || along > east*east+north*north
}

// wentRound reports a crossing aircraft whose taxi went round the end of the
// runway and never touched it: seen close in past the end, and now beside the
// runway and clear of it. Neither alone is enough. One past the end can be
// waiting to cross, and one beside the runway can be on its way up to it.
func wentRound(crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	return crossing.Rounding && meters > vacatedMeters && !pastTheEnd(runway, ownship)
}

// atItsOwnRunway reports a crossing aircraft whose taxi went round the end of the
// runway too wide to be seen close to it (wentRound): cleared from past the end,
// and now beside the runway, clear of it, and stopped at the hold line of the
// runway it is taxiing to.
func atItsOwnRunway(surface contract.Surface, crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	if !crossing.IssuedPastEnd || crossing.Destination == "" || meters <= vacatedMeters ||
		ownship.GroundspeedKts > stoppedKts || pastTheEnd(runway, ownship) || runway.Designates(crossing.Destination) {
		return false
	}
	own, known := runwayFor(surface, State{}, crossing.Destination, "")
	if !known {
		return false
	}
	here := ownship.Position()
	for _, node := range surface.Nodes {
		at := node.Position()
		if holdsFor(node, own.runway) && at.SurfaceMeters(here) <= atHoldLineMeters {
			return true
		}
	}
	return false
}

// place is where an aircraft was, as an event keeps it.
type place struct {
	LatitudeDeg  float64 `json:"latitudeDeg"`
	LongitudeDeg float64 `json:"longitudeDeg"`
}

// placeOf is where an aircraft is, or nil where its position cannot be used.
func placeOf(aircraft contract.AircraftState) *place {
	at := aircraft.Position()
	if !at.Usable() {
		return nil
	}
	return &place{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
}

func (p *place) point() geo.Point { return geo.At(p.LatitudeDeg, p.LongitudeDeg) }

// startedOff reports a crossing aircraft that is not where it was cleared from.
func startedOff(crossing Crossing, ownship contract.AircraftState) bool {
	at := ownship.Position()
	if crossing.IssuedAt == nil || !at.Usable() {
		return false
	}
	return at.SurfaceMeters(crossing.IssuedAt.point()) > startedMeters
}

// waitsWhereTold reports an aircraft stopped where it last heard about this crossing:
// told to hold short there, or cleared from there and the clearance taken back.
func waitsWhereTold(crossing Crossing, ownship contract.AircraftState) bool {
	at := ownship.Position()
	if ownship.GroundspeedKts > stoppedKts || !at.Usable() {
		return false
	}
	for _, told := range []*place{crossing.HeldAt, crossing.IssuedAt} {
		if told != nil && at.SurfaceMeters(told.point()) <= startedMeters {
			return true
		}
	}
	return false
}

// roundAndAway reports a crossing aircraft that has started round the end of the
// runway and turned away from it, moving or stopped in traffic. It is clear of the
// runway and of the line of it beyond the end, and farther from that line than
// where it was cleared, so it is not on its way up to it.
func roundAndAway(crossing Crossing, runway contract.Runway, ownship contract.AircraftState) bool {
	if !startedOff(crossing, ownship) || (!crossing.IssuedPastEnd && !pastTheEnd(runway, ownship)) {
		return false
	}
	meters := metersFromCentreline(runway, ownship.Position())
	return meters > vacatedMeters &&
		meters > metersFromCentreline(runway, crossing.IssuedAt.point())+tailClearMeters
}

// metersFromCentreline is how far a place is from the line of the runway, carried
// on beyond both ends. Zero where the runway cannot say.
func metersFromCentreline(runway contract.Runway, at geo.Point) float64 {
	if len(runway.Ends) != 2 || !at.Usable() {
		return 0
	}
	from := runway.Ends[0].Position()
	east, north := from.OffsetMeters(runway.Ends[1].Position())
	x, y := from.OffsetMeters(at)
	length := math.Hypot(east, north)
	if length == 0 {
		return 0
	}
	return math.Abs(x*north-y*east) / length
}

// acrossAndClear reports a crossing aircraft off the runway it crossed: past
// the hold line on the far side, all of it or stopped there, or farther than
// vacatedMeters where the field publishes no line.
func acrossAndClear(surface contract.Surface, crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	if meters > vacatedMeters || passedTheLine(crossing, ownship) {
		return true
	}
	if !overTheRunway(crossing, runway, ownship) {
		return false
	}
	line, found := holdLineNear(surface, runway, ownship.Position())
	if !found {
		return false
	}
	lineMeters, measurable := metersFromRunway(runway, stateAt(line.Position()))
	if !measurable {
		return false
	}
	return meters >= lineMeters+tailClearMeters ||
		(meters >= lineMeters && ownship.GroundspeedKts <= stoppedKts)
}

// wholePastTheLine reports an aircraft beside the runway with its tail past the nearest
// hold line. False where the field publishes none or its length is not known, and inside
// occupiedMeters, where others still count it as on the runway.
func (m *Module) wholePastTheLine(ctx context.Context, surface contract.Surface, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	line, found := holdLineNear(surface, runway, ownship.Position())
	if !found || meters <= occupiedMeters || m.sizes == nil {
		return false
	}
	size, known := m.sizes.AircraftSize(ctx, strings.TrimSpace(ownship.AircraftType))
	if !known || size.LengthFt <= 0 {
		return false
	}
	// Its position is taken as its middle.
	tail := max(tailClearMeters, size.LengthFt*0.3048/2)
	lineMeters, measurable := metersFromRunway(runway, stateAt(line.Position()))
	return measurable && meters >= lineMeters+tail
}

// holdLineNear is the hold line for this runway nearest a place, on the side of
// the runway the place is on.
func holdLineNear(surface contract.Surface, runway contract.Runway, at geo.Point) (contract.SurfaceNode, bool) {
	best, bestMeters, found := contract.SurfaceNode{}, 0.0, false
	side := sideOf(runway, at)
	for _, node := range surface.Nodes {
		if !holdsFor(node, runway) || sideOf(runway, node.Position()) != side {
			continue
		}
		nodePosition := node.Position()
		meters := nodePosition.SurfaceMeters(at)
		if meters > heldShortMeters || (found && meters >= bestMeters) {
			continue
		}
		best, bestMeters, found = node, meters, true
	}
	return best, found
}

func holdsFor(node contract.SurfaceNode, runway contract.Runway) bool {
	return node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway)
}

func stateAt(at geo.Point) contract.AircraftState {
	return contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
}

// holdLineBeyond reports that the hold line of the runway the aircraft is
// taxiing to is just across the one it is crossing: on the far side, near the
// departure end, with no other runway in between.
func holdLineBeyond(surface contract.Surface, crossing, next pavement, ownship contract.AircraftState) bool {
	threshold, _, found := ends(next)
	here := ownship.Position()
	side := sideOf(crossing.runway, here)
	if !found || side == 0 {
		return false
	}
	for _, node := range surface.Nodes {
		at := node.Position()
		if !holdsFor(node, next.runway) || sideOf(crossing.runway, at) != -side ||
			at.SurfaceMeters(here) > adjacentHoldMeters ||
			at.SurfaceMeters(threshold.Position()) > adjacentRunwayMeters {
			continue
		}
		if !runwayBetween(surface, crossing, next, here, at) {
			return true
		}
	}
	return false
}

// runwayBetween reports a third runway on the way from one place to another.
func runwayBetween(surface contract.Surface, crossing, next pavement, from, to geo.Point) bool {
	for _, runway := range surface.Runways {
		if len(runway.Ends) != 2 || strings.EqualFold(runway.Name(), crossing.runway.Name()) ||
			strings.EqualFold(runway.Name(), next.runway.Name()) {
			continue
		}
		if goesAcross(runway, from, to) {
			return true
		}
	}
	return false
}

// taxiSegment is a piece of taxiway the crossing aircraft needs.
type taxiSegment struct{ from, to geo.Point }

// noRoomBeyond is an aircraft standing where this one has to go to be clear of
// the runway: between the pavement and the far hold line, or on the taxiway
// just past it. Cleared across behind it, this one would stop on the runway.
//
// Which way the aircraft turns past the line is Ground's route and is not known
// here, so every taxiway leading on from it counts, except one that leads only
// to a stand or back to this runway. Where the field's diagram does not show
// how the runway is crossed, this reports nothing.
func noRoomBeyond(surface contract.Surface, on pavement, input contract.Input) (contract.Track, bool) {
	segments := farSide(surface, on.runway, input.World.Ownship.Position())
	for _, track := range input.World.Tracks {
		if !track.OnGround || flightOf(track) == input.Flight.ID {
			continue
		}
		at := track.Position()
		for _, segment := range segments {
			if at.MetersFromSegment(segment.from, segment.to) <= onTaxiwayMeters {
				return track, true
			}
		}
	}
	return contract.Track{}, false
}

// comingToTheFarLine is an arrival turning off another runway toward the hold line this
// one would cross to. The two would meet nose to nose with
// this one's tail on the runway. It is asked only before a crossing is given: whoever
// it is has gone by or stopped within a minute, and noRoomBeyond sees one that stopped.
func comingToTheFarLine(surface contract.Surface, on pavement, input contract.Input) (contract.Track, bool) {
	near, found := holdLineNear(surface, on.runway, input.World.Ownship.Position())
	if !found {
		return contract.Track{}, false
	}
	nodes, next := taxiways(surface)
	way := wayAcross(on.runway, nodes, next, near)
	if way == nil {
		return contract.Track{}, false
	}
	far := nodes[way[len(way)-1]]
	line := far.Position()
	for _, track := range input.World.Tracks {
		at := track.Position()
		if !track.OnGround || flightOf(track) == input.Flight.ID || track.Motion != contract.MotionMoving ||
			track.GroundspeedKts > turningOffKts || sideOf(on.runway, at) != sideOf(on.runway, line) {
			continue
		}
		if at.SurfaceMeters(line) <= comingMeters && offAnother(surface, on, at) && angleBetween(track.GroundTrackDeg, at.BearingTo(line)) <= comingDeg {
			return track, true
		}
	}
	return contract.Track{}, false
}

// offAnother reports a place on another runway or at its edge.
func offAnother(surface contract.Surface, on pavement, at geo.Point) bool {
	return slices.ContainsFunc(surface.Runways, func(runway contract.Runway) bool {
		meters, measurable := metersFromRunway(runway, stateAt(at))
		return measurable && meters <= occupiedMeters && !strings.EqualFold(runway.Name(), on.runway.Name())
	})
}

// farSide is the taxiway an aircraft at this hold line needs on the far side of
// the runway: from the edge of the pavement to the hold line there, and
// roomMeters past it.
func farSide(surface contract.Surface, runway contract.Runway, here geo.Point) []taxiSegment {
	near, found := holdLineNear(surface, runway, here)
	if !found {
		return nil
	}
	nodes, next := taxiways(surface)
	way := wayAcross(runway, nodes, next, near)
	if way == nil {
		return nil
	}
	var out []taxiSegment
	used := map[string]bool{}
	far := -sideOf(runway, near.Position())
	for i, id := range way {
		used[id] = true
		if i == 0 {
			continue
		}
		node := nodes[way[i-1]]
		to := nodes[id]
		if segment, beyond := offThePavement(runway, far, node.Position(), to.Position()); beyond {
			out = append(out, segment)
		}
	}
	return append(out, onwards(runway, nodes, next, used, way[len(way)-1])...)
}

// taxiways is the field's taxiways: every place on them, and where each leads.
func taxiways(surface contract.Surface) (nodes map[string]contract.SurfaceNode, next map[string][]string) {
	nodes = make(map[string]contract.SurfaceNode, len(surface.Nodes))
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	next = map[string][]string{}
	for _, edge := range surface.Edges {
		if edge.OnRunway {
			continue
		}
		next[edge.From] = append(next[edge.From], edge.To)
		if !edge.OneWay {
			next[edge.To] = append(next[edge.To], edge.From)
		}
	}
	return nodes, next
}

// wayAcross is the shortest taxi from this hold line over the runway to the
// first one on the other side.
func wayAcross(runway contract.Runway, nodes map[string]contract.SurfaceNode, next map[string][]string, near contract.SurfaceNode) []string {
	side := sideOf(runway, near.Position())
	meters, before, done := map[string]float64{near.ID: 0}, map[string]string{}, map[string]bool{}
	for {
		at, best := nearestLeft(meters, done)
		if at == "" || best > farLineMeters {
			return nil
		}
		done[at] = true
		node := nodes[at]
		if holdsFor(node, runway) && sideOf(runway, node.Position()) == -side {
			way := []string{at}
			for at != near.ID {
				at = before[at]
				way = append([]string{at}, way...)
			}
			return way
		}
		for _, to := range next[at] {
			node := nodes[at]
			nodePosition := node.Position()
			neighbour := nodes[to]
			so := best + nodePosition.SurfaceMeters(neighbour.Position())
			if known, seen := meters[to]; !seen || so < known {
				meters[to], before[to] = so, at
			}
		}
	}
}

// offThePavement is the part of a segment on the far side of the runway and off
// its pavement. An aircraft on the pavement itself is found by occupant.
func offThePavement(runway contract.Runway, far int, from, to geo.Point) (taxiSegment, bool) {
	const steps = 20
	edge := halfWidthMeters(runway)
	for i := 0; i <= steps; i++ {
		part := float64(i) / steps
		at := geo.At(from.LatitudeDeg+(to.LatitudeDeg-from.LatitudeDeg)*part,
			from.LongitudeDeg+(to.LongitudeDeg-from.LongitudeDeg)*part)
		meters, measurable := metersFromRunway(runway, stateAt(at))
		if measurable && meters > edge+onTaxiwayMeters && sideOf(runway, at) == far {
			return taxiSegment{from: at, to: to}, true
		}
	}
	return taxiSegment{}, false
}

// onwards is every taxiway leading on from the far hold line, as far as
// roomMeters of it.
func onwards(runway contract.Runway, nodes map[string]contract.SurfaceNode, next map[string][]string, used map[string]bool, from string) []taxiSegment {
	type step struct {
		id   string
		left float64
	}
	var out []taxiSegment
	for ahead := []step{{from, roomMeters}}; len(ahead) > 0; {
		at := ahead[0]
		ahead = ahead[1:]
		current := nodes[at.id]
		here := current.Position()
		for _, id := range next[at.id] {
			node := nodes[id]
			if used[id] || node.Kind == contract.SurfaceParking || holdsFor(node, runway) {
				continue
			}
			there, meters := node.Position(), here.SurfaceMeters(node.Position())
			if meters > at.left {
				part := at.left / meters
				there = geo.At(here.LatitudeDeg+(there.LatitudeDeg-here.LatitudeDeg)*part,
					here.LongitudeDeg+(there.LongitudeDeg-here.LongitudeDeg)*part)
			} else if used[id] = true; node.Kind != contract.SurfaceRunwayHold {
				// Beyond another runway's hold line is that runway, and an
				// aircraft on it is not in the way here.
				ahead = append(ahead, step{id, at.left - meters})
			}
			out = append(out, taxiSegment{from: here, to: there})
		}
	}
	return out
}
