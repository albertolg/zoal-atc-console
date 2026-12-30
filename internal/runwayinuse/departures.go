package runwayinuse

import (
	"context"
	"math"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// departures is what choosing between a field's parallels needs of its procedures and
// its taxiways. Nothing in it changes while the console runs, and a departure's runway
// is asked for on every report of it, so each part is worked out once.
type departures struct {
	fields  *Fields
	airport *navdata.Airport

	mutex  sync.Mutex
	turns  map[[2]string]int
	ways   *taxiways
	spread map[string]*spread
	// shares is what part of a flow's shared departures each runway takes (sharesOf).
	shares map[string]map[string]float64
	// spreading is held while one is worked out, so that it is done once.
	spreading sync.Mutex
}

func (f *Fields) departures(airport *navdata.Airport) *departures {
	held, _ := f.departing.LoadOrStore(airport.ICAO, &departures{fields: f, airport: airport,
		turns: map[[2]string]int{}, spread: map[string]*spread{}, shares: map[string]map[string]float64{}})
	return held.(*departures)
}

// turnOff is the way a SID turns off a runway (Fields.readTurn).
func (d *departures) turnOff(ctx context.Context, sid *contract.Procedure, runway string) int {
	key := [2]string{sid.Ident, contract.NormalizeRunway(runway)}
	d.mutex.Lock()
	turn, known := d.turns[key]
	d.mutex.Unlock()
	if known {
		return turn
	}
	turn = d.fields.readTurn(ctx, d.airport, sid, runway)
	if ctx.Err() == nil {
		d.mutex.Lock()
		d.turns[key] = turn
		d.mutex.Unlock()
	}
	return turn
}

// taxisClear reports whether an aircraft that would go to one runway end can taxi to
// another without crossing a runway. False where the field's taxi network does not say.
func (d *departures) taxisClear(from geo.Point, picked, wanted string) bool {
	runway, found := d.airport.Surface.FindRunway(picked)
	return found && onRunway(&d.airport.Surface, from) != runway.Name() && d.reaches(from, wanted)
}

// reaches reports whether an aircraft can taxi from a place to a runway end without
// crossing a runway.
func (d *departures) reaches(from geo.Point, wanted string) bool {
	d.mutex.Lock()
	if d.ways == nil {
		d.ways = taxiwaysOf(&d.airport.Surface)
	}
	ways := d.ways
	d.mutex.Unlock()
	part, found := ways.partAt(from)
	return found && ways.reaches[contract.NormalizeRunway(wanted)][part]
}

// entryMeters is how far from a runway's threshold the taxiway onto it may stop.
const entryMeters = 200.0

// taxiways is a field's taxi network without its runways. Two nodes in one part are
// joined on the ground without crossing a runway.
type taxiways struct {
	at   []geo.Point
	part []int
	// reaches is the parts that come up to each runway end.
	reaches map[string]map[int]bool
}

func taxiwaysOf(surface *contract.Surface) *taxiways {
	clear := map[string]geo.Point{}
	for _, node := range surface.Nodes {
		if at := node.Position(); onRunway(surface, at) == "" {
			clear[node.ID] = at
		}
	}
	next := map[string][]string{}
	for _, edge := range surface.Edges {
		a, clearA := clear[edge.From]
		b, clearB := clear[edge.To]
		if clearA && clearB && !edge.OnRunway && !crossesRunway(surface, a, b, "") {
			next[edge.From] = append(next[edge.From], edge.To)
			next[edge.To] = append(next[edge.To], edge.From)
		}
	}
	ways := &taxiways{reaches: map[string]map[int]bool{}}
	seen := map[string]bool{}
	for part, node := range surface.Nodes {
		if seen[node.ID] || len(next[node.ID]) == 0 {
			continue
		}
		seen[node.ID] = true
		for left := []string{node.ID}; len(left) > 0; {
			id := left[len(left)-1]
			left = left[:len(left)-1]
			ways.at, ways.part = append(ways.at, clear[id]), append(ways.part, part)
			for _, to := range next[id] {
				if !seen[to] {
					seen[to] = true
					left = append(left, to)
				}
			}
		}
	}
	for _, runway := range surface.Runways {
		for _, end := range runway.Ends {
			parts := map[int]bool{}
			for i, at := range ways.at {
				if !parts[ways.part[i]] && at.SurfaceMeters(end.Position()) <= entryMeters && !crossesRunway(surface, at, end.Position(), runway.Name()) {
					parts[ways.part[i]] = true
				}
			}
			ways.reaches[contract.NormalizeRunway(end.Ident)] = parts
		}
	}
	return ways
}

// partAt is the part of the network nearest a place.
func (w *taxiways) partAt(at geo.Point) (int, bool) {
	nearest, nearestMeters := 0, math.Inf(1)
	for i, node := range w.at {
		if meters := at.SurfaceMeters(node); meters < nearestMeters {
			nearest, nearestMeters = w.part[i], meters
		}
	}
	return nearest, len(w.at) > 0
}

// onRunway is the runway a place is on the pavement of, or nothing.
func onRunway(surface *contract.Surface, at geo.Point) string {
	for _, runway := range surface.Runways {
		half := runway.WidthFt * 0.3048 / 2
		if half <= 0 {
			half = commonHalfWidthM
		}
		meters, measured := runway.MetersFrom(contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg})
		if measured && meters <= half {
			return runway.Name()
		}
	}
	return ""
}

// crossesRunway reports whether a straight line crosses a runway, other than the one
// named.
func crossesRunway(surface *contract.Surface, from, to geo.Point, except string) bool {
	for _, runway := range surface.Runways {
		if len(runway.Ends) == 2 && runway.Name() != except &&
			linesCross(from, to, runway.Ends[0].Position(), runway.Ends[1].Position()) {
			return true
		}
	}
	return false
}

// linesCross reports whether two straight lines between places cross.
func linesCross(from, to, start, end geo.Point) bool {
	toEast, toNorth := from.OffsetMeters(to)
	startEast, startNorth := from.OffsetMeters(start)
	endEast, endNorth := from.OffsetMeters(end)
	side := func(east, north float64) float64 { return toEast*north - toNorth*east }
	alongEast, alongNorth := endEast-startEast, endNorth-startNorth
	other := func(east, north float64) float64 { return alongEast*(north-startNorth) - alongNorth*(east-startEast) }
	return side(startEast, startNorth)*side(endEast, endNorth) < 0 && other(0, 0)*other(toEast, toNorth) < 0
}
