package ground

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Every runway a route goes over is held short of, each time it goes over it.
//
// An aircraft does not stop after a crossing, and can be at the next hold line
// before anything can be said to it: Tower has to hand it back, the pilot has to
// change frequency, and the channel has to be free. So every hold short is given
// with the route and read back with it, and the aircraft is not offered for the
// first crossing until that is done (docs/ground.md, G113).

// HoldPoint is a hold line a route stops at: the runway, as it is said, and the
// place on the route. The place tells two crossings of one runway apart.
type HoldPoint struct {
	Runway string `json:"runway"`
	Line   string `json:"line"`
}

// holdAskAfter is how long after the last asking an aircraft standing at its
// first hold line is asked again for the hold shorts it has not read back.
const holdAskAfter = 2 * time.Minute

// crossingLines is the hold lines a route stops at on its way over runways, in
// order. The first is crossingLine. After it, a runway not met yet counts at its
// first line, and one met before counts again only where the route has been over
// it since and goes over it again: a diagram may have a line on each side of the
// pavement, and two before it.
func (d *diagram) crossingLines(path []string, destination contract.SurfaceNode) []contract.SurfaceNode {
	if len(path) < 2 {
		return nil
	}
	edges := d.segments(path)
	first, found := d.crossingLine(path[0], edges, destination)
	if !found {
		return nil
	}
	lines := []contract.SurfaceNode{first}
	at := slices.Index(path, first.ID)
	places := map[string]int{first.ID: at}
	for i := at + 1; i < len(path); i++ {
		node, known := d.nodes[path[i]]
		if !known || node.Kind != contract.SurfaceRunwayHold || node.ID == destination.ID {
			continue
		}
		runway, charted := d.surface.FindRunway(node.Runway)
		before := -1
		for _, line := range lines {
			if samePavement(d, line.Runway, node.Runway) {
				before = places[line.ID]
			}
		}
		switch {
		case before < 0:
			if d.leaving(path, i, node.Runway) || d.taxiedAlong(edges[:i], node.Runway) {
				continue
			}
		case d.overItsOwn(path, i, destination) && !d.overItsOwn(path, before, destination) && d.getsClear(path[before:i+1], runway):
			// The runway it is going to: what was passed on the way is no crossing.
			lines = slices.DeleteFunc(lines, func(line contract.SurfaceNode) bool { return places[line.ID] == before })
		case !charted || !d.goesOver(path, before, i, runway) || !d.goesOver(path, i, d.nextLine(path, i, runway), runway):
			continue
		}
		lines = append(lines, node)
		places[node.ID] = i
	}
	return lines
}

// overItsOwn reports a hold line on a path where the route goes over the runway it is
// going to depart from, on its way to the line it ends at. A route that ends at the
// line itself, as for an intersection departure, does not.
func (d *diagram) overItsOwn(path []string, at int, destination contract.SurfaceNode) bool {
	if at < 0 || at >= len(path) || destination.Kind != contract.SurfaceRunwayHold || path[at] == destination.ID ||
		slices.Index(path, destination.ID) < at {
		return false
	}
	line := d.nodes[path[at]]
	runway, charted := d.surface.FindRunway(destination.Runway)
	return charted && line.Kind == contract.SurfaceRunwayHold && runway.Designates(line.Runway) && d.entersFrom(path, at, runway)
}

// crossesItsOwn reports a taxi whose route goes over the runway it departs from.
func (d *diagram) crossesItsOwn(instruction TaxiInstruction) bool {
	for at := range instruction.Path {
		if instruction.DestinationRunway && d.overItsOwn(instruction.Path, at, d.nodes[instruction.DestinationNode]) {
			return true
		}
	}
	return false
}

// getsClear reports a path that is properly clear of a runway somewhere.
func (d *diagram) getsClear(path []string, runway contract.Runway) bool {
	return slices.ContainsFunc(path, func(id string) bool {
		node := d.nodes[id]
		meters, measurable := metersFromRunway(runway, contract.AircraftState{LatitudeDeg: node.LatitudeDeg, LongitudeDeg: node.LongitudeDeg})
		return measurable && meters > incursionClearMeters
	})
}

// atItsOwnCrossing reports that the hold short in force is where the taxi goes over the
// runway it departs from.
func (i *TaxiInstruction) atItsOwnCrossing(field *diagram) bool {
	return field != nil && i.DestinationRunway && i.HoldLine != "" &&
		field.overItsOwn(i.Path, slices.Index(i.Path, i.HoldLine), field.nodes[i.DestinationNode])
}

// segments is a path of places as the diagram's own segments between them.
func (d *diagram) segments(path []string) []contract.SurfaceEdge {
	edges := make([]contract.SurfaceEdge, 0, len(path))
	for i := 0; i+1 < len(path); i++ {
		segment := contract.SurfaceEdge{From: path[i], To: path[i+1]}
		for _, edge := range d.out[path[i]] {
			if edge.To == path[i+1] {
				segment = edge
				break
			}
		}
		edges = append(edges, segment)
	}
	return edges
}

// nextLine is where on a path the next hold line of a runway is, or its end.
func (d *diagram) nextLine(path []string, after int, runway contract.Runway) int {
	for i := after + 1; i < len(path); i++ {
		if node := d.nodes[path[i]]; node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway) {
			return i
		}
	}
	return len(path) - 1
}

// goesOver reports a path that is on a runway's pavement, or passes over its
// centreline, after one place on it and as far as another.
func (d *diagram) goesOver(path []string, from, to int, runway contract.Runway) bool {
	if len(runway.Ends) != 2 {
		return false
	}
	a := runway.Ends[0].Position()
	along, across := a.OffsetMeters(runway.Ends[1].Position())
	length := math.Hypot(along, across)
	if length == 0 {
		return false
	}
	along, across = along/length, across/length
	half := runway.WidthFt * 0.3048 / 2
	if half <= 0 {
		half = 22.5
	}
	frame := func(id string) (down, side float64) {
		node := d.nodes[id]
		east, north := a.OffsetMeters(node.Position())
		return east*along + north*across, east*across - north*along
	}
	down, side := frame(path[from])
	for i := from + 1; i <= to; i++ {
		nextDown, nextSide := frame(path[i])
		if math.Abs(nextSide) <= half && nextDown >= 0 && nextDown <= length {
			return true
		}
		if side*nextSide < 0 {
			if at := down + (nextDown-down)*side/(side-nextSide); at >= 0 && at <= length {
				return true
			}
		}
		down, side = nextDown, nextSide
	}
	return false
}

// holdPoints is the hold shorts a route is given with: every runway it goes
// over, or the one it is going to where it goes over none.
func (d *diagram) holdPoints(path []string, destination contract.SurfaceNode, flow string) []HoldPoint {
	lines := d.crossingLines(path, destination)
	if len(lines) == 0 && destination.Kind == contract.SurfaceRunwayHold {
		return []HoldPoint{{Runway: d.flowEnd(destination.Runway, flow)}}
	}
	holds := make([]HoldPoint, 0, len(lines))
	for _, line := range lines {
		holds = append(holds, HoldPoint{Runway: d.flowEnd(line.Runway, flow), Line: line.ID})
	}
	return holds
}

// holds is the hold short in force and those after it, in order.
func (i *TaxiInstruction) holds() []HoldPoint {
	if i.HoldShort == "" {
		return nil
	}
	return append([]HoldPoint{{Runway: i.HoldShort, Line: i.HoldLine}}, i.Later...)
}

// setHolds makes these the hold short in force and those after it.
func (i *TaxiInstruction) setHolds(holds []HoldPoint) {
	i.HoldShort, i.HoldLine, i.Later = "", "", nil
	if len(holds) > 0 {
		i.HoldShort, i.HoldLine, i.Later = holds[0].Runway, holds[0].Line, holds[1:]
	}
}

// owesHoldShorts reports a route over more than one runway whose hold shorts the
// pilot has never read back.
func (i *TaxiInstruction) owesHoldShorts() bool { return len(i.Later) > 0 && !i.HoldsReadBack }

// passedLines is how many of the path's first places are before the hold short in
// force. The aircraft has been over any hold line there.
func (i *TaxiInstruction) passedLines() int {
	return max(slices.Index(i.Path, i.HoldLine), 0)
}

// holdsAfter is the hold shorts left once the aircraft is across this runway, or
// the one of the runway it is going to. A runway that is none of them leaves them
// as they were.
//
// An instruction from before the lines were kept has them worked out from its
// route.
func holdsAfter(field *diagram, instruction *TaxiInstruction, crossed string) []HoldPoint {
	holds := instruction.holds()
	if instruction.HoldLine == "" && field != nil {
		holds = field.holdPoints(instruction.Path, field.nodes[instruction.DestinationNode], instruction.Flow)
	}
	for at, hold := range holds {
		if samePavement(field, hold.Runway, crossed) {
			if at+1 < len(holds) {
				return holds[at+1:]
			}
			return instruction.destinationHold(field)
		}
	}
	if len(holds) > 0 {
		return holds
	}
	return instruction.destinationHold(field)
}

// destinationHold is the hold short of the runway a taxi is going to. Its line is
// kept where the route has been over that runway, to tell it from the ones behind.
func (i *TaxiInstruction) destinationHold(field *diagram) []HoldPoint {
	if field != nil {
		if arrival, found := field.nodes[i.DestinationNode]; found && arrival.Kind == contract.SurfaceRunwayHold {
			hold := HoldPoint{Runway: field.flowEnd(arrival.Runway, i.Flow)}
			if field.crossesItsOwn(*i) {
				hold.Line = arrival.ID
			}
			return []HoldPoint{hold}
		}
	}
	if i.DestinationRunway {
		return []HoldPoint{{Runway: i.Destination}}
	}
	return nil
}

// runwaysOf is the runways of these hold shorts, in order.
func runwaysOf(holds []HoldPoint) []string {
	runways := make([]string, 0, len(holds))
	for _, hold := range holds {
		runways = append(runways, hold.Runway)
	}
	return runways
}

// sameRunways reports two lists of hold shorts that are said the same way.
func sameRunways(field *diagram, left, right []HoldPoint) bool {
	return slices.EqualFunc(left, right, func(l, r HoldPoint) bool { return samePavement(field, l.Runway, r.Runway) })
}

// pastTheRunway is a taxi's element for the rest of a route that goes over a
// runway it has just been over: the route from the far side of it, so that the
// hold short of that runway can only be the next one. Any other route keeps the
// element it was given with.
func (i *TaxiInstruction) pastTheRunway(field *diagram, crossed string) *contract.Element {
	if i.Taxi == nil || !samePavement(field, i.HoldShort, crossed) {
		return nil
	}
	runway, known := field.surface.FindRunway(crossed)
	next := slices.Index(i.Path, i.HoldLine)
	if !known || next < 0 {
		return nil
	}
	from := next
	for from > 0 && !field.goesOver(i.Path, from-1, from, runway) {
		from--
	}
	rest := *i
	rest.Path = i.Path[from:]
	element := taxiElement(field, rest, runwaysOf(i.holds()))
	return &element
}

// comingOff reports an aircraft moving away from, or stopped beside, a runway its
// route has just been over and goes over again: the hold short in force is the
// next time, and it has not turned back to it yet.
func comingOff(field *diagram, instruction TaxiInstruction, runway contract.Runway, ownship contract.AircraftState) bool {
	for _, id := range instruction.Path[:instruction.passedLines()] {
		if node := field.nodes[id]; node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway) {
			return !closingOn(runway, ownship)
		}
	}
	return false
}

// droppedHolds reports a runway of a route over several that is nowhere in what
// the pilot said, by its number. Whether the side is right is the model's to
// judge. A route with one hold short is judged by the shared readback alone, and so
// is a readback that is not in English.
func droppedHolds(instruction TaxiInstruction, transcript string) bool {
	if len(instruction.Later) == 0 || !strings.Contains(strings.ToLower(transcript), "short") {
		return false
	}
	said := spokenDigits(transcript)
	for _, runway := range runwaysOf(instruction.holds()) {
		number := strings.TrimLeft(strings.TrimRight(contract.NormalizeRunway(runway), "LRC"), "0")
		if number != "" && !strings.Contains(said, number) {
			return true
		}
	}
	return false
}

var digitWords = map[string]string{
	"zero": "0", "one": "1", "two": "2", "three": "3", "tree": "3", "four": "4", "fower": "4",
	"five": "5", "fife": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "niner": "9",
}

// spokenDigits is the digits in what was said, written or spelled, with a space
// where anything else came between.
func spokenDigits(transcript string) string {
	var out strings.Builder
	for _, word := range strings.FieldsFunc(strings.ToLower(transcript), func(r rune) bool {
		return !('a' <= r && r <= 'z') && !('0' <= r && r <= '9')
	}) {
		if digit, spelled := digitWords[word]; spelled {
			out.WriteString(digit)
			continue
		}
		digits := strings.TrimRight(word, "lrc")
		if digits != "" && strings.Trim(digits, "0123456789") == "" {
			out.WriteString(digits)
		}
		if digits != word || digits == "" || strings.Trim(digits, "0123456789") != "" {
			out.WriteString(" ")
		}
	}
	return out.String()
}

// closingOn reports an aircraft pointed at a runway's centreline from either
// side, near enough square to it to be going there.
func closingOn(runway contract.Runway, ownship contract.AircraftState) bool {
	meters, measured := metersFromRunway(runway, ownship)
	if !measured {
		return true
	}
	// Never past the centreline, beyond which the distance grows again and
	// an aircraft about to cross would look like one leaving.
	look := math.Min(closingLookMeters, meters)
	heading := ownship.HeadingDeg * math.Pi / 180
	next := ownship
	next.LatitudeDeg += look / metersPerDegree * math.Cos(heading)
	next.LongitudeDeg += look / metersPerDegree * math.Sin(heading) / math.Cos(ownship.LatitudeDeg*math.Pi/180)
	then, _ := metersFromRunway(runway, next)
	return meters-then >= look*closingShare
}
