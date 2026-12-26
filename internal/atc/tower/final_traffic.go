package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Whose final an aircraft is on.
//
// Traffic lined up with a runway is not always landing on it. It may be passing
// over far too high to land, or be on the final to the parallel beside it, whose
// centreline is nearer.

const (
	// landingFtPerNM and landingFtAbove are the highest an aircraft on final is
	// taken to be: about twice as steep as a three-degree path, from a circuit's
	// height over the threshold. Los Angeles held a departure for an airliner
	// passing over at 13,000 feet.
	landingFtPerNM = 600.0
	landingFtAbove = 1500.0
	// besideMeters is the 700 feet between centrelines at which aircraft of any
	// size may use two parallels the same way at once in visual conditions (FAA
	// JO 7110.65 3-8-3), less a couple of metres for how thresholds are drawn.
	besideMeters = 211.0
	// visualCeilingFt and visualMeters are the basic VFR minima of a control
	// zone (14 CFR 91.155): a thousand feet and three miles.
	visualCeilingFt = 1000
	visualMeters    = 4800
)

// landingHere is the input with only the traffic that can be on the final to
// this pavement: not what is too high to be landing, and not what is lined up
// better with a parallel.
func (m *Module) landingHere(ctx context.Context, surface contract.Surface, on pavement, input contract.Input) contract.Input {
	return m.withoutOthersFinals(ctx, surface, on, input, 0)
}

// departingHere is landingHere for a departure, which goes beside an arrival to
// the parallel only where the two runways are far enough apart and the weather
// is good enough to see. Arrivals not seen lately are where they can be by now.
func (m *Module) departingHere(ctx context.Context, surface contract.Surface, on pavement, input contract.Input) contract.Input {
	apart := besideMeters
	if !m.visual(ctx, input) {
		apart = math.Inf(1)
	}
	return byNow(on, m.withoutOthersFinals(ctx, surface, on, input, apart))
}

// withoutOthersFinals drops the airborne traffic too high to land here, and what
// is on the final to a parallel at least apart from this runway.
func (m *Module) withoutOthersFinals(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, apart float64) contract.Input {
	elevation, known := m.fieldElevation(ctx, input)
	kept := make([]contract.Track, 0, len(input.World.Tracks))
	for _, track := range input.World.Tracks {
		if !track.OnGround && (known && tooHighToLand(on.runway, track, elevation) || onParallelFinal(surface, on.runway, track, apart)) {
			continue
		}
		kept = append(kept, track)
	}
	input.World.Tracks = kept
	return input
}

// tooHighToLand reports an aircraft above anything flown down to this runway
// from where it is.
func tooHighToLand(runway contract.Runway, track contract.Track, elevationFt float64) bool {
	nearest := math.Inf(1)
	position := track.Position()
	for _, end := range runway.Ends {
		threshold := end.Position()
		nearest = math.Min(nearest, position.DistanceNM(threshold))
	}
	return !math.IsInf(nearest, 1) && track.AltitudeFtMSL > elevationFt+landingFtAbove+landingFtPerNM*nearest
}

// onParallelFinal reports an aircraft nearer the centreline of a parallel at
// least apart from this runway than to this runway's own.
func onParallelFinal(surface contract.Surface, runway contract.Runway, track contract.Track, apart float64) bool {
	own, measurable := offCentreline(runway, track.Position())
	if !measurable {
		return false
	}
	for _, other := range surface.Runways {
		if strings.EqualFold(other.Name(), runway.Name()) || !parallel(pavement{runway: runway}, pavement{runway: other}) {
			continue
		}
		off, measurable := offCentreline(other, track.Position())
		if !measurable || off >= own {
			continue
		}
		threshold := runway.Ends[0].Position()
		if between, measurable := offCentreline(other, threshold); measurable && between >= apart {
			return true
		}
	}
	return false
}

// offCentreline is how far a point is from a runway's centreline, extended both
// ways.
func offCentreline(runway contract.Runway, point geo.Point) (float64, bool) {
	if len(runway.Ends) != 2 {
		return 0, false
	}
	from := runway.Ends[0].Position()
	axisX, axisY := from.OffsetMeters(runway.Ends[1].Position())
	length := math.Hypot(axisX, axisY)
	if length == 0 {
		return 0, false
	}
	x, y := from.OffsetMeters(point)
	return math.Abs(x*axisY-y*axisX) / length, true
}

// visual reports a field whose own fresh report says pilots can see each other
// around it. With none, it is not taken to be.
func (m *Module) visual(ctx context.Context, input contract.Input) bool {
	observation, fresh := contract.FreshObservation(ctx, m.weather, input, staleObservation)
	if !fresh {
		return false
	}
	if observation.CAVOK {
		return true
	}
	ceiling := observation.CeilingFtAGL()
	return observation.VisibilityMeters >= visualMeters && (ceiling == 0 || ceiling >= visualCeilingFt)
}
