package approach

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A final that comes down more steeply than three degrees.
//
// Where an arrival is turned onto final depends on where the glidepath is at
// the altitude it is held at until established (FAA JO 7110.65 5-9-1). Taking
// a steeper glidepath for three degrees places that point miles too far out.
//
// The descent is the angle published on the last leg of the final, drawn back
// from the altitude published there: at the runway, or at a missed approach
// point short of it. It is not worked out from the final approach fix's
// altitude, because an ILS is met from that altitude, which is not a point on
// the glidepath, and many ordinary ILS approaches would read steep.

// steepDescent is a descent through a fix on final. The zero value is none
// published that is steeper than three degrees.
type steepDescent struct {
	fixFt, fixNM float64
	ftPerNM      float64
}

const (
	// steepestOrdinaryDeg is clear of the many published at up to 3.5 degrees,
	// which three degrees places final well enough for.
	steepestOrdinaryDeg = 3.7
	// steepestFlownDeg is past any published for an aeroplane: anything
	// steeper is an error in the data.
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
