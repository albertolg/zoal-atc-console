package ground

import (
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Two taxiways side by side along a runway are worked one way each, so that
// aircraft going opposite ways do not meet on either. No file publishes which
// way, so it is taken from the runway in use: the one beside the runway goes
// back to the departure threshold, where departures queue, and the one outside
// it goes the way the runway is used. When the field turns round, so do they.
//
// It is a preference and not a rule. A route goes against it where keeping to it
// would be much further, and nothing is refused for it.
const (
	// againstFactor is how much longer a metre taxied against a taxiway's
	// preferred direction counts than one along it.
	againstFactor = 1.5
	// alongsideDeg is how far from a runway's direction a taxiway may point and
	// still run along it.
	alongsideDeg = 15
	// besideRunwayMeters is how far from a runway's centreline its taxiways are
	// looked for, and pairMeters how far apart two of them may be.
	besideRunwayMeters = 500
	pairMeters         = 160
	// apartMeters is how far apart two pieces must be to be two taxiways.
	apartMeters = 35
)

// lane is a piece of taxiway along a runway: where it is down the runway, how far
// to the side, and which way it points.
type lane struct {
	edge     contract.SurfaceEdge
	from, to float64
	side     float64
	// withFlow is whether From to To is the way the runway is used.
	withFlow bool
}

// directed is a copy of the diagram whose routes prefer one direction on each of
// two parallel taxiways, for a field using this runway. It is the field's runway
// and not an aircraft's, so everybody is given the same directions.
func (d *diagram) directed(runway string) *diagram {
	flow, known := d.surface.FindRunway(runway)
	if !known || len(flow.Ends) != 2 {
		return d
	}
	end, named := namedEnd(flow, runway)
	if !named {
		return d
	}
	copied := *d
	copied.against = map[[2]string]bool{}
	for _, lanes := range d.lanesAlong(endHeading(flow, end.Ident)) {
		// Each piece votes by its length, so a taxiway runs one way for the whole
		// of its length along the runway, whatever starts and ends beside it.
		votes := map[string]float64{}
		for _, piece := range lanes {
			inside, outside := neighbours(piece, lanes)
			switch {
			case inside == 0 && outside:
				votes[piece.edge.Taxiway] -= piece.to - piece.from
			case inside == 1:
				votes[piece.edge.Taxiway] += piece.to - piece.from
			}
		}
		for _, piece := range lanes {
			vote := votes[piece.edge.Taxiway]
			if vote == 0 {
				continue
			}
			wrong := [2]string{piece.edge.From, piece.edge.To}
			if piece.withFlow == (vote > 0) {
				wrong = [2]string{piece.edge.To, piece.edge.From}
			}
			copied.against[wrong] = true
		}
	}
	return &copied
}

// lanesAlong is the named taxiways along each runway used in this direction, by
// runway and the side of it they are on. A piece belongs to the runway nearest
// it.
func (d *diagram) lanesAlong(headingDeg float64) map[string][]lane {
	type strip struct {
		name        string
		start       geo.Point
		east, north float64
		length      float64
	}
	var strips []strip
	for _, runway := range d.surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		for i, end := range runway.Ends {
			if headingDifference(endHeading(runway, end.Ident), headingDeg) > parallelFlowDeg {
				continue
			}
			start := end.Position()
			other := runway.Ends[1-i]
			east, north := start.OffsetMeters(other.Position())
			if length := math.Hypot(east, north); length > 0 {
				strips = append(strips, strip{end.Ident, start, east / length, north / length, length})
			}
		}
	}
	lanes := map[string][]lane{}
	for _, edge := range d.surface.Edges {
		a, foundA := d.nodes[edge.From]
		b, foundB := d.nodes[edge.To]
		if edge.OnRunway || strings.TrimSpace(edge.Taxiway) == "" || !foundA || !foundB {
			continue
		}
		key, best := "", lane{side: besideRunwayMeters}
		for _, strip := range strips {
			east, north := strip.start.OffsetMeters(a.Position())
			toEast, toNorth := strip.start.OffsetMeters(b.Position())
			from, to := east*strip.east+north*strip.north, toEast*strip.east+toNorth*strip.north
			sideA, sideB := east*strip.north-north*strip.east, toEast*strip.north-toNorth*strip.east
			side := (sideA + sideB) / 2
			middle := (from + to) / 2
			if math.Abs(side) >= best.side || middle < 0 || middle > strip.length ||
				math.Abs(sideB-sideA) > math.Abs(to-from)*math.Tan(alongsideDeg*math.Pi/180) {
				continue
			}
			best = lane{edge: edge, from: math.Min(from, to), to: math.Max(from, to), side: math.Abs(side), withFlow: to > from}
			key = strip.name + "+"
			if side < 0 {
				key = strip.name + "-"
			}
		}
		if key != "" {
			lanes[key] = append(lanes[key], best)
		}
	}
	return lanes
}

// neighbours is what else runs along the runway beside the middle of this piece:
// how many taxiways are between it and the runway, and whether there is one just
// outside it. One further than pairMeters inside it leaves it unpaired, which is
// said as more than one.
func neighbours(piece lane, lanes []lane) (inside int, outside bool) {
	middle := (piece.from + piece.to) / 2
	names := map[string]bool{}
	near := false
	for _, other := range lanes {
		if other.edge.Taxiway == piece.edge.Taxiway || middle < other.from || middle > other.to {
			continue
		}
		gap := piece.side - other.side
		switch {
		case gap >= apartMeters:
			names[other.edge.Taxiway] = true
			near = near || gap <= pairMeters
		case gap <= -apartMeters && gap >= -pairMeters:
			outside = true
		}
	}
	if len(names) == 1 && !near {
		return 2, outside
	}
	return len(names), outside
}
