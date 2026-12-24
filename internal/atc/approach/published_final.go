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
// Into Washington National on 13 December every arrival on RNAV runway 19 was
// given the wrong heading. The field's variation was read by taking the
// approach's published course from the runway's true one, and there the two are
// not the same line: runway 19 lies 173 true, and the RNAV's final segment is
// flown on 150 magnetic, 38 degrees off it. The variation came out 25 degrees
// east where it is 11 west, so every heading this position said was 36 degrees
// from the one it meant. A base of 095 was said as "zero six zero" and flown as
// said: the arrivals flew past their final, were told to "check heading" for
// flying what they had been told, and circled until the frequency was full of
// traffic alerts (A86).
//
// Of 29,871 approaches in that cycle 2,390, at 1,421 fields, publish a final
// course more than ten degrees off their runway: offset RNAVs, and ones whose
// final segment begins on a base leg. The variation is the field's, so it is
// read from the runway only where the approach runs down it; and the final an
// arrival is vectored to is the line the procedure publishes, through its
// fixes, as an offset localizer's already was (alongLocalizer).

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
