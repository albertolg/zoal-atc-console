package approach

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// abeam is an aircraft a number of miles out on f's final and beside it.
func abeam(f final, outboundNM, leftNM, altitudeFt float64) contract.AircraftState {
	east := -f.unitEast*outboundNM - f.unitNorth*leftNM
	north := -f.unitNorth*outboundNM + f.unitEast*leftNM
	return contract.AircraftState{
		LatitudeDeg:   f.thresholdLat + north/60,
		LongitudeDeg:  f.thresholdLon + east/(60*math.Cos(f.thresholdLat*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, HeadingDeg: f.trueCourse + 180,
	}
}

// A44: abeam the field low, the downwind turns in at the least gate; at
// 10,000 feet it is flown out until the height to lose fits a normal descent
// (FAA JO 7110.65 4-8-1), so the base is not too high to turn in from.
func TestTheDownwindIsAsLongAsTheHeightNeeds(t *testing.T) {
	f := runwayFinal(99)
	f.interceptFt = 3000

	low := abeam(f, 0, 6, 3500)
	assert.InDelta(t, f.leastGate(low), f.gate(low), 0.001)

	high := abeam(f, 0, 6, 10000)
	gate := f.gate(high)
	assert.Greater(t, gate, f.leastGate(high))
	assert.LessOrEqual(t, high.AltitudeFtMSL-3000, f.trackMilesVia(high, gate)*normalDescentFtPerNM)
	assert.Greater(t, high.AltitudeFtMSL-3000, f.trackMilesVia(high, gate-1)*normalDescentFtPerNM,
		"no longer than it needs")
}
