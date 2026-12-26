package approach

import (
	"context"
	"math"
	"sort"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Arrivals turned on to parallel finals.
//
// Aircraft turning on to parallel approaches are a thousand feet apart until they
// are established (FAA JO 7110.65 5-9-7). Every arrival is held at the altitude its
// approach is joined at until then, so of the parallels a field is landing on, every
// other one is joined a thousand feet higher, and further out, where the glidepath is
// at that altitude.
const (
	// parallelRiseFt is that thousand feet.
	parallelRiseFt = 1000
	// parallelDeg is how nearly two runways point the same way to be parallel.
	parallelDeg = 15.0
)

// riseFor is how much higher than published an arrival joins this runway's final:
// nothing for the leftmost of the parallels being landed on, a thousand feet for the
// next, and so on across. Every arrival gives one runway one answer, because it is
// the field's configuration and not the traffic that decides. ParallelAbove is a
// neighbour joined that much higher than this one.
func (m *Module) riseFor(ctx context.Context, input contract.Input, surface contract.Surface, f final) (feet int, parallelAbove bool) {
	if m.inUse == nil || !hasParallel(surface, f) {
		return 0, false
	}
	use, known, err := m.inUse.InUse(ctx, input.Station.Facility, contract.ArrivalQuery(input))
	if err != nil || !known {
		return 0, false
	}
	landing := map[string]bool{}
	for _, end := range use.Arrivals {
		landing[contract.NormalizeRunway(end)] = true
	}
	if !landing[f.runway] {
		return 0, false
	}
	var across []float64
	for _, end := range parallelEnds(surface, f) {
		if landing[contract.NormalizeRunway(end.Ident)] {
			_, left := f.position(end.LatitudeDeg, end.LongitudeDeg)
			across = append(across, left)
		}
	}
	// Leftmost first. This final is at zero.
	sort.Sort(sort.Reverse(sort.Float64Slice(across)))
	place := 0
	for _, left := range across {
		if left > 0 {
			place++
		}
	}
	return place % 2 * parallelRiseFt, place%2 == 0 && len(across) > 0
}

// hasParallel is whether another runway end points this final's way.
func hasParallel(surface contract.Surface, f final) bool { return len(parallelEnds(surface, f)) > 0 }

// parallelEnds is the ends of other runways landed on in this final's direction.
func parallelEnds(surface contract.Surface, f final) []contract.RunwayEnd {
	var ends []contract.RunwayEnd
	for _, pavement := range surface.Runways {
		if len(pavement.Ends) != 2 {
			continue
		}
		for i, end := range pavement.Ends {
			if contract.NormalizeRunway(end.Ident) == f.runway {
				continue
			}
			from := end.Position()
			east, north := from.OffsetMeters(pavement.Ends[1-i].Position())
			course := math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
			if math.Abs(math.Mod(course-f.trueCourse+540, 360)-180) <= parallelDeg {
				ends = append(ends, end)
			}
		}
	}
	return ends
}
