package ground

import (
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// linePlace is where a hold line is, as Tower is told it.
type linePlace struct {
	LatitudeDeg  float64 `json:"latitudeDeg"`
	LongitudeDeg float64 `json:"longitudeDeg"`
}

// onlyPasses reports a taxi standing at a hold line for a runway it never goes over: a
// taxiway beside the runway, or under its approach, with a line drawn across it. The
// answer is the last line for that runway on the way, or nil for a taxi that crosses.
//
// It has to stay on its own side of the runway to the end of the route, and of the line
// of the runway beyond both ends. One that goes over later, past another line, is
// given that crossing with this one, and one that goes round the end is watched as a
// crossing is.
func (d *diagram) onlyPasses(taxi TaxiInstruction, crossed string) *linePlace {
	if d == nil || taxi.HoldLine == "" || !samePavement(d, taxi.HoldShort, crossed) ||
		taxi.DestinationRunway && samePavement(d, taxi.Destination, crossed) {
		return nil
	}
	at := slices.Index(taxi.Path, taxi.HoldLine)
	runway, charted := d.surface.FindRunway(crossed)
	if at < 0 || !charted || len(runway.Ends) != 2 {
		return nil
	}
	start := runway.Ends[0].Position()
	along, across := start.OffsetMeters(runway.Ends[1].Position())
	var side float64
	line, another := d.nodes[taxi.HoldLine], false
	for _, id := range taxi.Path[at:] {
		node, known := d.nodes[id]
		if !known {
			return nil
		}
		east, north := start.OffsetMeters(node.Position())
		off := east*across - north*along
		if off == 0 || off*side < 0 {
			return nil
		}
		side = off
		if node.Kind != contract.SurfaceRunwayHold {
			continue
		}
		if !runway.Designates(node.Runway) {
			another = true
		} else if !another {
			line = node
		}
	}
	return &linePlace{LatitudeDeg: line.LatitudeDeg, LongitudeDeg: line.LongitudeDeg}
}

// sparingLines is a route without the hold lines it would only pass, where a way no more than
// stopMeters longer has fewer stops and goes over no more runways. The cost of a route counts
// a stop where it goes nearer to the runway, and past the end of one it goes away.
//
// The stop is not all it costs. A line past the end of a runway can lead through the line that
// runway's departures leave from, and an aircraft waiting at the first can stand in the way of one
// at the second.
func (d *diagram) sparingLines(from string, facing facing, candidates []contract.SurfaceNode, fromThreshold []float64, path []contract.SurfaceEdge, arrival contract.SurfaceNode) ([]contract.SurfaceEdge, contract.SurfaceNode) {
	for range mostOpenWays {
		places := nodeIDs(from, path)
		at := d.passedLine(places, arrival)
		if at <= 0 {
			return path, arrival
		}
		d = d.without(places[at-1], places[at])
		other, to, found := d.routeAnyWay(from, facing, candidates, fromThreshold)
		if !found {
			return path, arrival
		}
		around := nodeIDs(from, other)
		_, open := d.openEntry(facing.at, around, to)
		if open || len(d.crossingLines(around, to)) >= len(d.crossingLines(places, arrival)) ||
			d.crossings(other) > d.crossings(path) || d.metersOf(from, other) > d.metersOf(from, path)+stopMeters {
			return path, arrival
		}
		path, arrival = other, to
	}
	return path, arrival
}

// passedLine is where on a route the first hold line is that it stops at and only passes, 0 for none.
func (d *diagram) passedLine(places []string, arrival contract.SurfaceNode) int {
	for _, line := range d.crossingLines(places, arrival) {
		taxi := TaxiInstruction{Path: places, HoldLine: line.ID, HoldShort: line.Runway,
			DestinationRunway: arrival.Kind == contract.SurfaceRunwayHold, Destination: arrival.Runway}
		if d.onlyPasses(taxi, line.Runway) != nil {
			return slices.Index(places, line.ID)
		}
	}
	return 0
}
