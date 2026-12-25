package approach

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// sydney34L is the ILS 34L final at Sydney Kingsford Smith: 348 true, from
// abeam the glideslope antenna, with 3,000 feet to intercept.
func sydney34L() final {
	radians := 348.0 * math.Pi / 180
	return final{
		runway: "34L", thresholdLat: -33.96141667, thresholdLon: 151.18138889,
		unitEast: math.Sin(radians), unitNorth: math.Cos(radians), trueCourse: 348, variation: 13,
		interceptFt: 3000, field: contract.Airport{ElevationFt: 21},
		procedure: contract.Procedure{Kind: contract.ProcedureApproach, Ident: "I34L", Approach: contract.ApproachILS},
	}
}

// anz1551 is an aircraft on a base for 34L, heading 233, at the point given.
func anz1551(latitude, longitude, altitude, groundspeed float64) contract.AircraftState {
	return contract.AircraftState{
		LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: altitude,
		HeadingDeg: 233, GroundspeedKts: groundspeed,
	}
}

// The turn onto final is judged from where the aircraft will roll out, not from
// where it stands. At 266 knots and 115 degrees to the course, the turn in is
// due over five miles beside final. Judged from where it stands it still looks
// in time 1.7 miles beside final, where the turn would carry it through.
func TestTheTurnOntoFinalLeadsForTheTurn(t *testing.T) {
	f := sydney34L()
	early := anz1551(-34.1742596, 151.339743, 3731, 265.3)
	due := anz1551(-34.1818962, 151.328154, 3531, 265.9)
	given := anz1551(-34.2125906, 151.28158, 2998, 266)

	assert.True(t, f.joinsInTime(given), "the old judgement: in time, 1.7 miles beside final")
	assert.True(t, f.throughFinal(given), "and it was already through")

	assert.False(t, f.joinsInTimeOnceTurned(early), "eleven miles out it would join inside the gate")
	assert.False(t, f.throughFinal(early))

	assert.True(t, f.joinsInTimeOnceTurned(due), "the turn in is due")
	assert.False(t, f.throughFinal(due))
	_, beside := f.position(due.LatitudeDeg, due.LongitudeDeg)
	assert.Greater(t, math.Abs(beside), 4.0, "over four miles beside final")
	_, after := f.rolledOut(due)
	assert.Less(t, math.Abs(after), 1.0, "and it rolls out close to the localizer, on this side of it")
	assert.Equal(t, math.Signbit(beside), math.Signbit(after))
}

// An aircraft already converging at the intercept angle turns barely at all,
// and rolls out where a straight line puts it.
func TestAnAircraftOnTheInterceptHeadingNeedsNoLead(t *testing.T) {
	f := sydney34L()
	on := contract.AircraftState{LatitudeDeg: -34.15, LongitudeDeg: 151.24, HeadingDeg: 318, GroundspeedKts: 180}
	out, left := f.position(on.LatitudeDeg, on.LongitudeDeg)
	rOut, rLeft := f.rolledOut(on)
	travelled := 180.0 / 3600 * (turnLeadSeconds + 1)
	assert.InDelta(t, travelled, math.Hypot(rOut-out, rLeft-left), 0.05)
}
