package approach

import (
	"context"
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level given for traffic, and who else is at it.
//
// A level is separated where nobody is predicted to be met there, each flying
// straight on. Arrivals turn, and the one already at a level a few miles off is met a
// minute later. So where another separated level is nobody's, that one is given
// instead. Nothing waits for it, and where every one is somebody's the nearest is
// given.

// climbApartNM is how near another aircraft at a level is before a climb for traffic
// goes to the next one. It is less than waitsApartNM, which a descent stopped short
// uses: to stop higher costs nothing, and to climb higher takes longer.
const climbApartNM = 10.0

// levelTaken reports another aircraft within that many miles that is at a level or was
// given it, or one less than a thousand feet from it.
func (m *Module) levelTaken(ctx context.Context, input contract.Input, level int, withinNM float64) bool {
	ownship := input.World.Ownship
	position := ownship.Position()
	near := func(feet float64) bool { return math.Abs(feet-float64(level)) < oppositeBaseFt }
	return slices.ContainsFunc(m.others(ctx, input), func(other otherAircraft) bool {
		flying := math.Abs(other.Track.VerticalSpeedFpm) <= levelFlightFpm && near(other.Track.AltitudeFtMSL)
		return (flying || near(other.TargetFt)) && position.DistanceNM(other.Track.Position()) < withinNM
	})
}

// stopApart is where a descent is stopped short of traffic: the separated level found
// for it, or the next up that is nobody's.
func (m *Module) stopApart(ctx context.Context, input contract.Input, stopFt int) int {
	highest := input.World.Ownship.AltitudeFtMSL - partWayMarginFt
	for level := stopFt; float64(level) <= highest; level += 1000 {
		if _, lost := m.conflict(ctx, input, level); !lost && !m.levelTaken(ctx, input, level, waitsApartNM) {
			return level
		}
	}
	return stopFt
}
