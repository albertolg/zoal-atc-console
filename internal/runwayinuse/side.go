package runwayinuse

import (
	"context"
	"hash/fnv"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// An arrival to parallel runways lands on the side it comes from.
//
// Spread over the parallels by flight ID alone, arrivals from the north were
// given the southern runway as often as the northern one, and the streams
// crossed in front of the field (#1518). So the parallels are shared out from
// left to right: those from the left take the left half of them, those from the
// right the right half, and a middle runway takes some of each.
//
// Runways that converge are shared out the same way, by where their finals are:
// Miami lands on 26R and 30, and 26R's final is the northern one.
//
// The side is read from what the flight filed and never from where it is, so
// every role gives one aircraft one runway for as long as it flies.

const (
	// parallelDeg is how nearly two runways point the same way to be parallel.
	parallelDeg = 15.0
	// straightInDeg is how near the line of the runways an arrival comes from to
	// be from neither side, and spread over all of them. Everybody from the east
	// coast reaches Los Angeles a little north of that line: at 15 degrees, four
	// arrivals in five on 9 December had the northern runway for their side.
	straightInDeg = 30.0
	// convergingDeg is how far apart two landing courses may be and still have a
	// left and a right to an arrival. Miami's 26R and 30 are 31 apart.
	convergingDeg = 60.0
	// finalMeters is how far out on their finals converging runways are put in
	// order: ten miles, where arrivals have joined them.
	finalMeters = 10 * 1852.0
)

// forArrival is the one of the uses an arrival is given. There is at least one.
func forArrival(airport *navdata.Airport, uses []navdata.FlowRule, flightID string,
	comesFrom func() (geo.Point, bool)) navdata.FlowRule {
	h := fnv.New32a()
	_, _ = h.Write([]byte(flightID))
	spread := h.Sum32()
	byID := uses[spread%uint32(len(uses))]
	if len(uses) < 2 || comesFrom == nil {
		return byID
	}
	across, courseDeg, ordered := leftToRight(airport, uses)
	if !ordered {
		return byID
	}
	from, known := comesFrom()
	if !known {
		return byID
	}
	field := geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	if !field.Usable() || !from.Usable() {
		return byID
	}
	// Clockwise from the way they land: 0 to 180 is the pilots' right.
	relative := math.Mod(field.BearingTo(from)-courseDeg+360, 360)
	if off := math.Mod(relative, 180); off < straightInDeg || off > 180-straightInDeg {
		return byID
	}
	n := uint32(len(across))
	// Where in its half of the parallels this flight falls. Counted in half
	// runways, because the middle one of three is in both halves.
	place := spread % n
	if relative < 180 {
		place += n
	}
	return across[place/2]
}

// leftToRight is the uses' runways from the left as an arrival sees them, each
// end once, and the true course they are landed on, the middle one where they
// converge. False where there are not two, or two point too far apart to have a
// side.
func leftToRight(airport *navdata.Airport, uses []navdata.FlowRule) ([]navdata.FlowRule, float64, bool) {
	type placed struct {
		use    navdata.FlowRule
		at     geo.Point
		course float64
		right  float64
	}
	var ends []placed
	for _, use := range uses {
		ident := contract.NormalizeRunway(use.Runway)
		if slices.ContainsFunc(ends, func(p placed) bool { return contract.NormalizeRunway(p.use.Runway) == ident }) {
			continue
		}
		at, course, found := landing(airport, ident)
		if !found {
			return nil, 0, false
		}
		ends = append(ends, placed{use: use, at: at, course: course})
	}
	if len(ends) < 2 {
		return nil, 0, false
	}
	first := ends[0]
	least, most := 0.0, 0.0
	for _, end := range ends {
		turned := math.Mod(end.course-first.course+540, 360) - 180
		least, most = math.Min(least, turned), math.Max(most, turned)
	}
	course, out := first.course, 0.0
	switch {
	case most-least > convergingDeg:
		return nil, 0, false
	case most > parallelDeg || least < -parallelDeg:
		course, out = math.Mod(first.course+(least+most)/2+360, 360), finalMeters
	}
	sin, cos := math.Sincos(course * math.Pi / 180)
	for i := range ends {
		east, north := first.at.OffsetMeters(ends[i].at)
		finalSin, finalCos := math.Sincos(ends[i].course * math.Pi / 180)
		east, north = east-out*finalSin, north-out*finalCos
		ends[i].right = east*cos - north*sin
	}
	slices.SortStableFunc(ends, func(a, b placed) int {
		switch {
		case a.right < b.right:
			return -1
		case a.right > b.right:
			return 1
		}
		return 0
	})
	across := make([]navdata.FlowRule, len(ends))
	for i, end := range ends {
		across[i] = end.use
	}
	return across, course, true
}

// landing is where a runway end is and the true course flown onto it.
func landing(airport *navdata.Airport, ident string) (geo.Point, float64, bool) {
	for _, runway := range airport.Surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		for i, end := range runway.Ends {
			if contract.NormalizeRunway(end.Ident) == ident {
				at := end.Position()
				return at, at.BearingTo(runway.Ends[1-i].Position()), true
			}
		}
	}
	return geo.Point{}, 0, false
}

// comesFrom is where an arrival filed to come from: the gate of the arrival
// procedure it filed, where its transitions converge, or its origin where it
// filed none the field publishes.
func (f *Fields) comesFrom(ctx context.Context, airport *navdata.Airport, query contract.RunwayQuery) func() (geo.Point, bool) {
	return func() (geo.Point, bool) {
		for _, procedure := range airport.Procedures {
			if procedure.Kind != contract.ProcedureSTAR || !strings.EqualFold(procedure.Ident, strings.TrimSpace(query.Procedure)) {
				continue
			}
			fix, found, err := f.dataset.Fix(ctx, procedure.Gate(), airport.LatitudeDeg, airport.LongitudeDeg)
			if err == nil && found {
				return geo.At(fix.LatitudeDeg, fix.LongitudeDeg), true
			}
			break
		}
		origin, found, err := f.dataset.Airport(ctx, query.Origin)
		if err != nil || !found {
			return geo.Point{}, false
		}
		return geo.At(origin.LatitudeDeg, origin.LongitudeDeg), true
	}
}
