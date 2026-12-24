package approach_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// descending is an approach to 08R of a kind at an angle, from BUBUL twelve miles
// out at 6,200 feet, with its final approach fix nine miles out at 4,700.
func descending(kind contract.ApproachKind, angle float64) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureApproach, Ident: "X08R", Approach: kind, Runways: []string{"08R"},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "BUBUL", Path: "IF", AltitudeFt: 6200, AltitudeRule: "+"},
			{Fix: "TAVPI", Path: "CF", CourseDeg: 83, AltitudeFt: 4700, AltitudeRule: "+", DescentDeg: angle, Role: contract.FixFinalApproach},
			{Fix: "RW08R", Path: "CF", CourseDeg: 83, AltitudeFt: 424, AltitudeRule: "@", DescentDeg: angle, Role: contract.FixMissedApproachPoint},
			{Path: "CA", CourseDeg: 83, AltitudeFt: 2000, DescentDeg: 9, Missed: true},
		}}},
	}
}

// Down to Aspen's 15 at 4.55 degrees: final is joined where the published
// descent is at the altitude, not where three degrees would be (A97). An ILS is
// no different, and the altitude at its fix, which it is met from, says nothing:
// Toronto's read as five degrees.
func TestASteepFinalIsJoinedWhereItIsPublished(t *testing.T) {
	joined := func(procedure contract.Procedure) float64 {
		f := startingAt(relativeTo(-24, 6, 279, 12000))
		h := arrivalOver(t, nil, f.world(), procedure)
		f.flown(t, h, nil)
		require.NotNil(t, approachState(t, h).Approach, f.words())
		out, _ := onFinal08R(f.at)
		return out
	}
	// 6,200 feet is twelve miles out at 4.5 degrees, and eighteen at three.
	ordinary := joined(descending(contract.ApproachILS, 3))
	for _, kind := range []contract.ApproachKind{contract.ApproachILS, contract.ApproachLocaliser} {
		steep := joined(descending(kind, 4.5))
		assert.Less(t, steep, 17.0, kind)
		assert.Greater(t, ordinary, steep+3, kind)
		for _, angle := range []float64{0, 3.5, 30} {
			assert.InDelta(t, ordinary, joined(descending(kind, angle)), 0.01, "%s at %.1f", kind, angle)
		}
	}
}

// A missed approach point short of the runway is where the descent is drawn back
// from, as Aspen's CEYAG is, 2.6 miles out.
func TestASteepFinalIsDrawnFromItsMissedApproachPoint(t *testing.T) {
	joined := func(short bool) float64 {
		procedure := descending(contract.ApproachLocaliser, 4.5)
		legs := procedure.Segments[0].Legs
		if short {
			legs[2].Fix, legs[2].AltitudeFt = "TAVPI", 4724
		}
		// With no final approach fix in either, so that only the anchor differs.
		procedure.Segments[0].Legs = append(legs[:1:1], legs[2:]...)
		f := startingAt(relativeTo(-24, 6, 279, 12000))
		h := arrivalOver(t, nil, f.world(), procedure)
		f.flown(t, h, nil)
		require.NotNil(t, approachState(t, h).Approach, f.words())
		out, _ := onFinal08R(f.at)
		return out
	}
	assert.InDelta(t, joined(false), joined(true), 0.5)
}
