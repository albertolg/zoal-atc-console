package approach

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A final that does not run down the runway.
//
// Some approaches publish a final course well off their runway: offset RNAVs,
// and ones whose final segment begins on a base leg. The difference between
// the published course and the runway's true course is then not the magnetic
// variation, and using it as such makes every heading said wrong by the
// offset. The variation is the field's, so it is read from the runway only
// where the approach runs down it. The final an arrival is vectored to is the
// line the procedure publishes through its fixes, as for an offset localizer
// (alongLocalizer).

const (
	// sameCourseDeg is how far a variation read off a procedure may lie from
	// the field's own and still be the same number: further, and the procedure
	// is not flown on the runway's course. The field's may come from its
	// painted runway numbers, which are good to about five degrees.
	sameCourseDeg = 10.0
	// offsetFinalMostDeg is the most a final segment may be off the runway and
	// still be the line an arrival is vectored to. Past square to it the
	// segment leads away from the runway: a reversal, or a leg flown before
	// the turn in.
	offsetFinalMostDeg = 90.0
	// offsetLegLeastNM is the shortest leg a course is taken from.
	offsetLegLeastNM = 0.5
)

// variationFor is the variation headings are said with: the one the procedure
// shows against the true course it is flown on, where that is plainly the same
// as the field's, and otherwise the field's.
func variationFor(trueCourse float64, publishedCourse int, field contract.Airport) float64 {
	if publishedCourse <= 0 {
		if field.MagneticVariationKnown {
			return field.MagneticVariationDeg
		}
		return 0
	}
	shown := angleBetween(trueCourse, float64(publishedCourse))
	if field.MagneticVariationKnown && math.Abs(angleBetween(shown, field.MagneticVariationDeg)) > sameCourseDeg {
		return field.MagneticVariationDeg
	}
	return shown
}

// alongPublished is final moved onto the course the procedure's final segment
// publishes, where that is not the runway's: the line through its first
// straight leg, with the distance still to fly from there to the threshold, by
// way of the fixes after it, kept as the distance out on final.
func (m *Module) alongPublished(ctx context.Context, f final) final {
	if m.fixes == nil {
		return f
	}
	legs := finalLegs(f.procedure)
	points := make([]geo.Point, 0, len(legs))
	at := geo.At(f.thresholdLat, f.thresholdLon)
	for _, leg := range legs {
		fix, found, err := m.fixes.Fix(ctx, leg.Fix, at.LatitudeDeg, at.LongitudeDeg)
		if err != nil || !found {
			return f
		}
		points = append(points, geo.At(fix.LatitudeDeg, fix.LongitudeDeg))
	}
	for i := 1; i < len(points); i++ {
		if legs[i].Path != "TF" && legs[i].Path != "CF" || points[i-1].DistanceNM(points[i]) < offsetLegLeastNM {
			continue
		}
		course := points[i-1].BearingTo(points[i])
		off := math.Abs(angleBetween(course, f.trueCourse))
		if off <= offsetLocalizerDeg || off > offsetFinalMostDeg {
			return f
		}
		miles := points[len(points)-1].DistanceNM(at)
		for j := i + 1; j < len(points); j++ {
			miles += points[j-1].DistanceNM(points[j])
		}
		end := points[i].Ahead(course, miles, time.Hour)
		radians := course * math.Pi / 180
		f.thresholdLat, f.thresholdLon = end.LatitudeDeg, end.LongitudeDeg
		f.unitEast, f.unitNorth = math.Sin(radians), math.Cos(radians)
		f.trueCourse = course
		f.variation = variationFor(course, legs[i].CourseDeg, f.field)
		return f
	}
	return f
}

// finalLegs are the legs of a procedure's final segment that end at a fix
// before the runway.
func finalLegs(procedure contract.Procedure) []contract.ProcedureLeg {
	var legs []contract.ProcedureLeg
	for _, segment := range procedure.Segments {
		if segment.Kind != contract.SegmentFinal {
			continue
		}
		for _, leg := range segment.Legs {
			if leg.Missed || leg.Fix == "" || strings.HasPrefix(leg.Fix, "RW") {
				continue
			}
			legs = append(legs, leg)
		}
		break
	}
	return legs
}
