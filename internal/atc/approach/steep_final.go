package approach

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A final that comes down more steeply than three degrees (A97).
//
// Where an arrival is turned onto final depends on where the glidepath is at the
// altitude it is held at until established (FAA JO 7110.65 5-9-1), and this
// position took every glidepath for three degrees. The localizer to Aspen's 15
// comes down at 4.55: three degrees puts 13,600 feet eighteen miles out, and the
// procedure puts it under thirteen, so arrivals were taken five miles further up a
// valley between mountains than the approach asks.
//
// The descent is the angle published on the last leg of the final, drawn back from
// the altitude published there: at the runway, or at a missed approach point short
// of it. Not worked out from that altitude and the final approach fix's, which is
// how it began. An ILS is met from the altitude at its fix, which is not a point on
// the glidepath: 317 of the 6,332 ILS and GLS approaches in cycle 2612 would have
// read steep that are not, every ILS into Toronto among them.

// steepDescent is a descent through a fix on final. The zero value is none
// published that is steeper than three degrees.
type steepDescent struct {
	fixFt, fixNM float64
	ftPerNM      float64
}

const (
	// steepestOrdinaryDeg is clear of the many published at up to 3.5 degrees,
	// for which three places final well enough.
	steepestOrdinaryDeg = 3.7
	// steepestFlownDeg is past any published for an aeroplane: more is an error
	// in the data.
	steepestFlownDeg = 10.0
)

// steepDescentOf is the steep descent a final publishes, if it does.
func (m *Module) steepDescentOf(ctx context.Context, f final) steepDescent {
	var last contract.ProcedureLeg
	for _, segment := range f.procedure.Segments {
		if segment.Kind != contract.SegmentFinal {
			continue
		}
		for _, leg := range segment.Legs {
			if leg.Missed {
				break
			}
			if leg.DescentDeg > 0 && leg.AltitudeFt > 0 {
				last = leg
			}
		}
	}
	if last.DescentDeg <= steepestOrdinaryDeg || last.DescentDeg > steepestFlownDeg {
		return steepDescent{}
	}
	path := steepDescent{
		fixFt:   float64(last.AltitudeFt),
		ftPerNM: math.Tan(last.DescentDeg*math.Pi/180) * metersPerNauticalMile / 0.3048,
	}
	if strings.HasPrefix(strings.ToUpper(last.Fix), "RW") {
		return path
	}
	if m.fixes == nil {
		return steepDescent{}
	}
	fix, found, err := m.fixes.Fix(ctx, last.Fix, f.thresholdLat, f.thresholdLon)
	if err != nil || !found {
		return steepDescent{}
	}
	path.fixNM, _ = f.position(fix.LatitudeDeg, fix.LongitudeDeg)
	return path
}
