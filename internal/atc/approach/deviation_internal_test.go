package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// bermuda30 is the ILS Y 30 at Bermuda as the cycle publishes it: CF30, the
// intermediate fix, at 2,000 feet and FF30, the final approach fix, at 1,500.
func bermuda30() final {
	f := runwayFinal(281.5)
	f.field = contract.Airport{ElevationFt: 12}
	f.procedure = contract.Procedure{Kind: contract.ProcedureApproach, Ident: "I30-Y", Approach: contract.ApproachILS,
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "CF30", Path: "IF", AltitudeFt: 2000, Role: contract.FixFinalApproachCourse},
			{Fix: "FF30", Path: "CF", CourseDeg: 297, AltitudeFt: 1500, Role: contract.FixFinalApproach},
			{Fix: "RW30", Path: "CF", CourseDeg: 297, AltitudeFt: 71, Role: contract.FixMissedApproachPoint},
		}}}}
	_, f.interceptFt = publishedFinal(f.procedure)
	f.fixFt = finalFixAltitude(f.procedure)
	return f
}

// The approach gate is a mile outside the final approach fix, not outside
// wherever the final segment starts (FAA JO 7110.65 5-9-1).
func TestTheGateIsMeasuredFromTheFinalApproachFix(t *testing.T) {
	f := bermuda30()
	assert.Equal(t, 2000, f.interceptFt, "held at the intermediate fix's altitude until established")
	assert.Equal(t, 1500, f.fixFt)
	own := abeam(f, 16.6, -4.8, 3000)
	// FF30 is 4.7 miles out on the glidepath; the gate a mile further, and
	// the join two miles beyond that.
	assert.InDelta(t, (1500.0-12)/glidepathFtPerNM+approachGateNM+joinOutsideGateNM, f.earliestJoinNM(own), 0.01)
	assert.Less(t, f.earliestJoinNM(own), 8.0)

	// A procedure that marks no fix is measured from where it is joined.
	f.fixFt = 0
	assert.InDelta(t, (2000.0-12)/glidepathFtPerNM+approachGateNM+joinOutsideGateNM, f.earliestJoinNM(own), 0.01)
}

// Converging on the ILS Y 30 at 3,000 feet, 16.6 miles out and 4.8 beside
// final, with 2,000 assigned, the aircraft has ten miles of intercept to come
// down in and needs no extension.
func TestHeightStillToLoseOnTheInterceptIsNotTooHigh(t *testing.T) {
	f := bermuda30()
	own := abeam(f, 16.6, -4.8, 3000)
	own.HeadingDeg = 267
	assert.False(t, f.tooHigh(own))
	assert.LessOrEqual(t, f.excessFt(own), 0.0)

	// The same place at 8,000 feet still has more than the intercept can take
	// off: the descent stops at the join altitude's glidepath, and it is too
	// high.
	own.AltitudeFtMSL = 8000
	assert.True(t, f.tooHigh(own))

	// Two miles of intercept take 600 feet off, not 1,700.
	abeamClose := abeam(f, 9, -1, 4000)
	abeamClose.HeadingDeg = f.trueCourse - 30
	assert.True(t, f.tooHigh(abeamClose))
}
