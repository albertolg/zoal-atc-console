package navdata

import (
	"fmt"
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Hold lines the taxi network does not give.
//
// A runway's hold line is where its protected area begins, and the network says
// that segment by segment (buildSurface). Where it leaves a way onto the runway
// out, the line is looked for in this order (#1589):
//
//  1. The hold line painted across the taxiway in the scenery.
//  2. The place where the runway's area gives way to another runway's.
//  3. The published distance from the runway, where nothing is drawn at all.
//
// The node says which (contract.SurfaceNode.HoldSource). None is added on the
// pavement of another runway, inside another runway's own holding distance, or
// on a way that has been over another runway first: an aircraft stopped there
// would be stopped on that runway. None is added for a runway the network draws
// no protected area for: Montreal's 10/28 is closed, and is a taxiway now.

const (
	// holdLineWithinM is how far from a runway's centreline its hold line may
	// be. Ground takes an aircraft farther out to have nothing to do with the
	// runway.
	holdLineWithinM = 120.0
	// holdLineStepM is how finely a taxiway is looked along for the pavement of
	// another runway.
	holdLineStepM = 2.0
	// holdLineApartM is how near a place on the network has to be to be the
	// line itself, rather than a new place on the segment.
	holdLineApartM = 1.0
	metresPerFoot  = 0.3048
	// atOneLineM is how far from a hold line an aircraft waiting at it can be, by
	// Tower's measure. Two lines nearer each other than that are one place to
	// wait at.
	atOneLineM = 60.0
	// vacatedM is how far from a runway Tower takes an aircraft to be off it, and
	// vacatedLineM how near one of its hold lines has to be to be off it by being
	// past the line instead (tower's vacatedMeters and heldShortMeters).
	vacatedM     = 150.0
	vacatedLineM = 300.0
	// departureEntryM is how much farther from the end of a runway than the
	// nearest hold line another can be and still be where Ground sends a
	// departure (its fullLengthSlackMeters, and a little for rounding).
	departureEntryM = 155.0
)

// paintedLine is one stretch of a painted runway hold line: the runway is to
// the left of it, looking from its first end to its second (apt.dat 12.00, line
// types 4 and 54).
type paintedLine struct{ from, to geo.Point }

// paintedRow collects the painted runway hold lines out of the rows that draw
// pavement and lines.
type paintedRow struct {
	lines []paintedLine
	first geo.Point
	last  geo.Point
	drawn bool
	hold  bool
}

// read takes one row. 110, 120 and 130 begin a shape, 111 to 116 are its
// places, and 113 and 114 close it. A place carries the type of the line that
// leaves it.
func (p *paintedRow) read(fields []string) {
	code := fields[0]
	if code == "110" || code == "120" || code == "130" {
		p.drawn, p.hold = false, false
		return
	}
	types := 3
	if code == "112" || code == "114" || code == "116" {
		// A curve's control point comes first.
		types = 5
	}
	if len(fields) < 3 {
		return
	}
	at := geo.At(number(fields[1]), number(fields[2]))
	if p.hold {
		p.lines = append(p.lines, paintedLine{p.last, at})
	}
	hold := false
	for _, kind := range fields[min(types, len(fields)):] {
		hold = hold || kind == "4" || kind == "54"
	}
	if !p.drawn {
		p.first = at
	}
	p.drawn, p.last, p.hold = true, at, hold
	switch code {
	case "113", "114":
		if hold {
			p.lines = append(p.lines, paintedLine{at, p.first})
		}
		p.drawn, p.hold = false, false
	case "115", "116":
		p.drawn, p.hold = false, false
	}
}

// holdingDistanceM is how far from a runway's centreline its holding position
// is published to be, in metres.
//
// Neither rule can be read exactly, because apt.dat does not say what a runway
// was designed for, so it is the greatest distance the table gives a runway of
// this width or length. Too far out is on the safe side.
//
//   - FAA AC 150/5300-13B Change 1, tables G-1 to G-12, "Runway centerline to:
//     Holding Position". Runways 150 feet wide: 250 or 280 feet. 75 and 100
//     feet: 250 at most. 60 feet: 200 with a visibility of 3/4 mile or more.
//     Footnote 8: "Increase this distance 1 foot (0.3 m) for each 100 feet
//     (30.5 m) above sea level."
//   - ICAO Annex 14 Volume I, table 3-2, precision approach: 60 metres for code
//     numbers 1 and 2, 90 for 3 and 4. 3.12.7 adds for elevation: "up to an
//     elevation of 2 000 m (6 600 ft); 1 m for every 100 m (330 ft) in excess
//     of 700 m (2 300 ft)", then "13 m plus 1.5 m for every 100 m". The code
//     number is by reference field length (table 1-1), 3 from 1,200 metres, and
//     the length of the runway stands in for it.
func holdingDistanceM(runway *contract.Runway, standard contract.Standard, elevationFt float64) float64 {
	if standard == contract.StandardFAA {
		feet := 200.0
		switch {
		case runway.WidthFt >= 145:
			feet = 280
		case runway.WidthFt >= 70:
			feet = 250
		}
		return (feet + math.Max(0, elevationFt)/100) * metresPerFoot
	}
	if runwayLengthM(runway) < 1200 {
		return 60
	}
	metres := 90.0
	switch elevation := elevationFt * metresPerFoot; {
	case elevation > 2000:
		metres += 13 + 1.5*(elevation-2000)/100
	case elevation > 700:
		metres += (elevation - 700) / 100
	}
	return metres
}

// holdLines adds the lines a network leaves out.
type holdLines struct {
	surface *contract.Surface
	// protected marks the segments inside a hold line, one per edge.
	protected *[]bool
	painted   []paintedLine
	// ends is, by place, the runways whose protected area ends there.
	ends      map[string][]string
	distanceM func(*contract.Runway) float64
	at        map[string]int
	touching  map[string][]int
	added     int
}

// foundLine is a place for a hold line: on a segment, the fraction of the way
// along it from the runway's side.
type foundLine struct {
	step   approachStep
	part   float64
	source string
	// outM is how far along the way out from the runway it is.
	outM float64
	// inner is the segments between it and the runway.
	inner []int
}

// approachStep is one segment of a way onto a runway, taken from the runway
// outward.
type approachStep struct {
	edge     int
	from, to string
}

// approach is a way onto a runway, followed outward from the pavement.
type approach struct {
	runway *contract.Runway
	// line is the drawn line found for it, and published the one the rule gives,
	// used where nothing is drawn anywhere on the way.
	line, published *foundLine
	// settled is a way that has a line, or can have no published one.
	settled bool
	seen    map[string]bool
}

// approachSoFar is how a way has gone up to one segment of it.
type approachSoFar struct {
	outM float64
	// inner is the segments passed.
	inner []int
	// painted is a painted line gone over with no line of the network's yet.
	painted *foundLine
	// branched is a way with a junction on it and no line before it. A line
	// beyond a junction would stop an aircraft that only taxies past the runway.
	branched bool
}

// addHoldLines puts a hold line on every way onto a runway that has none and
// where one can be.
func addHoldLines(surface *contract.Surface, protected *[]bool, painted []paintedLine, ends map[string][]string, distanceM func(*contract.Runway) float64) {
	h := &holdLines{surface: surface, protected: protected, painted: painted, ends: ends, distanceM: distanceM}
	h.index()
	drawn := map[int]bool{}
	for _, node := range surface.Nodes {
		if node.Kind != contract.SurfaceRunwayHold {
			continue
		}
		for i := range surface.Runways {
			runway := &surface.Runways[i]
			// One on the pavement is where a taxiway with no area meets the
			// runway's own segments, and draws nothing.
			if len(runway.Ends) == 2 && runway.Designates(node.Runway) && !onRunway(runway, node.Position()) {
				drawn[i] = true
			}
		}
	}
	for more := true; more; {
		// A line added for one runway can be what makes room for another's.
		more = false
		for i := range surface.Runways {
			runway := &surface.Runways[i]
			if !drawn[i] || len(runway.Ends) != 2 || runwayLengthM(runway) <= 0 {
				continue
			}
			// Each line added can split a segment, so the ways on are looked
			// at again after it.
			for h.addOne(runway) {
				h.index()
				more = true
			}
		}
	}
}

func (h *holdLines) index() {
	h.at, h.touching = make(map[string]int, len(h.surface.Nodes)), make(map[string][]int, len(h.surface.Nodes))
	for i, node := range h.surface.Nodes {
		h.at[node.ID] = i
	}
	for i, edge := range h.surface.Edges {
		h.touching[edge.From] = append(h.touching[edge.From], i)
		h.touching[edge.To] = append(h.touching[edge.To], i)
	}
}

func (h *holdLines) place(id string) geo.Point { return h.surface.Nodes[h.at[id]].Position() }

// addOne adds the first line missing from this runway, and reports whether
// there was one.
func (h *holdLines) addOne(runway *contract.Runway) bool {
	for i, edge := range h.surface.Edges {
		if edge.OnRunway {
			continue
		}
		from, to := h.place(edge.From), h.place(edge.To)
		fromOn, toOn := onRunway(runway, from), onRunway(runway, to)
		over := !fromOn && !toOn && overRunway(runway, from, to)
		var ways []approachStep
		if toOn && !fromOn || over {
			ways = append(ways, approachStep{edge: i, from: edge.To, to: edge.From})
		}
		if fromOn && !toOn || over {
			ways = append(ways, approachStep{edge: i, from: edge.From, to: edge.To})
		}
		for _, way := range ways {
			found := &approach{runway: runway, seen: map[string]bool{way.from: true}}
			h.follow(found, way, approachSoFar{})
			line := found.line
			if line == nil && !found.settled {
				line = found.published
			}
			if line != nil && !h.wouldBeDepartedFrom(runway, line) && h.draw(runway, line) {
				return true
			}
		}
	}
	return false
}

// wouldBeDepartedFrom reports a line Ground would send departures to. It takes a
// departure to the lines nearest the end it departs from, so one added there
// would move them: at Miami, every departure from 30 would be sent over 27 to
// reach it. The lines the network has say where a runway is departed from.
func (h *holdLines) wouldBeDepartedFrom(runway *contract.Runway, line *foundLine) bool {
	at := along(h.place(line.step.from), h.place(line.step.to), line.part)
	for _, end := range runway.Ends {
		threshold, nearest := end.Position(), math.Inf(1)
		for _, node := range h.surface.Nodes {
			if node.Kind == contract.SurfaceRunwayHold && node.HoldSource == "" && runway.Designates(node.Runway) {
				nearest = min(nearest, threshold.SurfaceMeters(node.Position()))
			}
		}
		if threshold.SurfaceMeters(at) <= nearest+departureEntryM {
			return true
		}
	}
	return false
}

// follow looks for the line along one segment of a way, and then along what
// leads on from it.
func (h *holdLines) follow(way *approach, step approachStep, past approachSoFar) {
	if way.line != nil {
		return
	}
	from, to := h.place(step.from), h.place(step.to)
	length := from.SurfaceMeters(to)
	past.inner = append(slices.Clone(past.inner), step.edge)
	reach := h.clearAlong(way.runway, from, to)
	lineAt := func(part float64, source string) *foundLine {
		return &foundLine{step: step, part: part, source: source, outM: past.outM + part*length, inner: past.inner}
	}
	if past.painted == nil && !past.branched {
		if part, found := h.paintedAcross(way.runway, from, to); found && part < reach && h.clearOfOthers(way.runway, along(from, to, part)) {
			past.painted = lineAt(part, contract.HoldSourcePainted)
		}
	}
	if reach <= 1 {
		// Another runway is in the way.
		way.settled, way.line = true, past.painted
		return
	}
	if way.published == nil && !past.branched && h.enters(step) {
		if part, found := h.atDistance(way.runway, from, to); found && h.clearOfOthers(way.runway, along(from, to, part)) {
			way.published = lineAt(part, contract.HoldSourcePublished)
		}
	}
	past.outM += length
	node := h.surface.Nodes[h.at[step.to]]
	switch {
	case way.seen[step.to] || onRunway(way.runway, to):
		way.settled, way.line = true, past.painted
		return
	case node.Kind == contract.SurfaceRunwayHold:
		h.meetsLine(way, node, past)
		return
	case h.endsHere(way.runway, step.to):
		way.settled = true
		switch {
		case past.painted != nil:
			way.line = past.painted
		case len(h.ends[step.to]) > 1 && way.published != nil:
			// The place is another runway's line too, and it can only be one.
			way.line = way.published
		case !past.branched && h.clearOfOthers(way.runway, to):
			way.line = lineAt(1, contract.HoldSourceZone)
			way.line.outM = past.outM
		}
		return
	case metresFromRunway(way.runway, to) > holdLineWithinM:
		way.line = past.painted
		return
	}
	way.seen[step.to] = true
	var onward []approachStep
	for _, i := range h.touching[step.to] {
		edge := h.surface.Edges[i]
		switch {
		case i == step.edge:
		case edge.OnRunway:
			way.settled = true
		case edge.To == step.to:
			onward = append(onward, approachStep{edge: i, from: step.to, to: edge.From})
		default:
			onward = append(onward, approachStep{edge: i, from: step.to, to: edge.To})
		}
	}
	if len(onward) == 0 {
		way.line = past.painted
	}
	if len(onward) > 1 {
		if past.painted == nil {
			past.branched = true
		}
	}
	for _, next := range onward {
		h.follow(way, next, past)
	}
}

// meetsLine is a way that has come to a hold line the network has. One for this
// runway is its line. One for another runway leaves room for this runway's only
// where an aircraft at the one is not also at the other.
func (h *holdLines) meetsLine(way *approach, node contract.SurfaceNode, past approachSoFar) {
	if way.runway.Designates(node.Runway) {
		way.settled = true
		return
	}
	if past.painted != nil && past.outM-past.painted.outM > atOneLineM {
		way.line = past.painted
	}
	if way.published != nil && past.outM-way.published.outM <= atOneLineM || way.published == nil {
		way.settled = true
	}
}

// enters reports a segment an aircraft may taxi toward the runway. One drawn
// only as the way off has nobody to stop.
func (h *holdLines) enters(step approachStep) bool {
	edge := h.surface.Edges[step.edge]
	return !edge.OneWay || edge.To == step.from
}

// endsHere reports a place where this runway's protected area ends.
func (h *holdLines) endsHere(runway *contract.Runway, id string) bool {
	return slices.ContainsFunc(h.ends[id], runway.Designates)
}

// clearAlong is how much of a segment, from the runway outward, is reached
// before the pavement of another runway: more than 1 where none is met. A
// segment over the runway begins at its centreline.
func (h *holdLines) clearAlong(runway *contract.Runway, from, to geo.Point) float64 {
	steps := math.Ceil(from.SurfaceMeters(to)/holdLineStepM) + 1
	begins := centrelineAlong(runway, from, to)
	for i := 0.0; i <= steps; i++ {
		part := i / steps
		if part < begins {
			continue
		}
		at := along(from, to, part)
		for j := range h.surface.Runways {
			other := &h.surface.Runways[j]
			if len(other.Ends) == 2 && other != runway && onRunway(other, at) {
				return part
			}
		}
	}
	return 2
}

// clearOfOthers reports a place an aircraft can stop at and be done with every
// other runway: not inside the holding distance of one, and where Tower takes it
// to be off the one it has just crossed.
func (h *holdLines) clearOfOthers(runway *contract.Runway, at geo.Point) bool {
	for i := range h.surface.Runways {
		other := &h.surface.Runways[i]
		if len(other.Ends) != 2 || other == runway {
			continue
		}
		if metres := metresFromRunway(other, at); metres < h.distanceM(other) || metres <= vacatedM && !h.pastALine(other, at, metres) {
			return false
		}
	}
	return true
}

// pastALine reports a place on the far side of a hold line of a runway nearby, on
// its own side of the runway.
func (h *holdLines) pastALine(runway *contract.Runway, at geo.Point, metres float64) bool {
	_, side := alongside(runway, at)
	for _, node := range h.surface.Nodes {
		if node.Kind != contract.SurfaceRunwayHold || !runway.Designates(node.Runway) {
			continue
		}
		line := node.Position()
		_, lineSide := alongside(runway, line)
		if side*lineSide > 0 && at.SurfaceMeters(line) <= vacatedLineM && metresFromRunway(runway, line) <= metres {
			return true
		}
	}
	return false
}

// paintedAcross is how far along a segment, from the runway outward, it goes
// over a painted hold line that has the runway behind it.
func (h *holdLines) paintedAcross(runway *contract.Runway, from, to geo.Point) (float64, bool) {
	begins := centrelineAlong(runway, from, to)
	outEast, outNorth := from.OffsetMeters(to)
	best, found := math.Inf(1), false
	for _, line := range h.painted {
		aEast, aNorth := from.OffsetMeters(line.from)
		bEast, bNorth := from.OffsetMeters(line.to)
		lineEast, lineNorth := bEast-aEast, bNorth-aNorth
		// Going out has to go over it from its left to its right.
		across := outEast*lineNorth - outNorth*lineEast
		if across <= 0 {
			continue
		}
		part := (aEast*lineNorth - aNorth*lineEast) / across
		onLine := (aEast*outNorth - aNorth*outEast) / across
		if part < begins || part > 1 || onLine < 0 || onLine > 1 || part >= best {
			continue
		}
		at := along(from, to, part)
		if onRunway(runway, at) || metresFromRunway(runway, at) > holdLineWithinM {
			continue
		}
		best, found = part, true
	}
	return best, found
}

// atDistance is how far along a segment it first is the published distance from
// the runway.
func (h *holdLines) atDistance(runway *contract.Runway, from, to geo.Point) (float64, bool) {
	wanted := h.distanceM(runway)
	if metresFromRunway(runway, to) < wanted {
		return 0, false
	}
	near, far := math.Max(0, centrelineAlong(runway, from, to)), 1.0
	for range 30 {
		middle := (near + far) / 2
		if metresFromRunway(runway, along(from, to, middle)) < wanted {
			near = middle
		} else {
			far = middle
		}
	}
	return far, true
}

// draw puts the line on the diagram: at a place of the network where it is
// within a metre of one, and otherwise at a new place on the segment. Where the
// nearest place is a junction, it cannot be put there without stopping
// everybody who goes through it, and nothing is drawn.
func (h *holdLines) draw(runway *contract.Runway, line *foundLine) bool {
	from, to := h.place(line.step.from), h.place(line.step.to)
	length := from.SurfaceMeters(to)
	id := ""
	switch {
	case line.part*length < holdLineApartM:
		id = line.step.from
	case (1-line.part)*length < holdLineApartM:
		id = line.step.to
	}
	if id != "" {
		node := &h.surface.Nodes[h.at[id]]
		if node.Kind != contract.SurfaceTaxiway || len(h.touching[id]) > 2 {
			return false
		}
	} else {
		id = fmt.Sprintf("h%d", h.added)
		part := line.part
		outward := h.surface.Edges[line.step.edge].From == line.step.from
		if !outward {
			part = 1 - part
		}
		splitEdge(h.surface, h.protected, line.step.edge, part, id)
		h.added++
		if !outward {
			// The half next to the runway is the new one.
			line.inner[len(line.inner)-1] = len(h.surface.Edges) - 1
		}
		h.index()
	}
	node := &h.surface.Nodes[h.at[id]]
	node.Kind, node.Name, node.HoldSource = contract.SurfaceRunwayHold, "", line.source
	node.Runway = nearestEnd(runway, node.Position())
	for _, i := range line.inner {
		(*h.protected)[i] = true
	}
	return true
}

// nearestEnd is the name of the end of a runway nearest a place.
func nearestEnd(runway *contract.Runway, at geo.Point) string {
	if at.SurfaceMeters(runway.Ends[1].Position()) < at.SurfaceMeters(runway.Ends[0].Position()) {
		return runway.Ends[1].Ident
	}
	return runway.Ends[0].Ident
}

// metresFromRunway is how far a place is from a runway's centreline, or from the
// nearer end of it.
func metresFromRunway(runway *contract.Runway, at geo.Point) float64 {
	return at.MetersFromSegment(runway.Ends[0].Position(), runway.Ends[1].Position())
}

// centrelineAlong is how far along a segment it goes over a runway's
// centreline, and 0 where it does not.
func centrelineAlong(runway *contract.Runway, from, to geo.Point) float64 {
	if !overRunway(runway, from, to) {
		return 0
	}
	_, fromSide := alongside(runway, from)
	_, toSide := alongside(runway, to)
	return fromSide / (fromSide - toSide)
}

// along is the place this fraction of the way from one to another.
func along(from, to geo.Point, part float64) geo.Point {
	return geo.At(from.LatitudeDeg+part*(to.LatitudeDeg-from.LatitudeDeg),
		from.LongitudeDeg+part*(to.LongitudeDeg-from.LongitudeDeg))
}
