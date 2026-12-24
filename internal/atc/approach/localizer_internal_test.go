package approach

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func runwayFinal(trueCourse float64) final {
	radians := trueCourse * math.Pi / 180
	return final{
		runway: "19", thresholdLat: 38.86, thresholdLon: -77.04,
		unitEast: math.Sin(radians), unitNorth: math.Cos(radians), trueCourse: trueCourse,
		procedure: contract.Procedure{Kind: contract.ProcedureApproach, Ident: "X19", Approach: contract.ApproachLDA},
	}
}

// An LDA whose course is forty degrees off the runway is flown on its own
// course, measured from where that course passes the threshold.
func TestAnOffsetLocalizerIsFlownOnItsOwnCourse(t *testing.T) {
	f := runwayFinal(175)
	f.field = contract.Airport{MagneticVariationDeg: -10.6, MagneticVariationKnown: true}
	moved := f.alongLocalizer(contract.Localizer{
		Runway: "19", CourseTrueDeg: 136, LatitudeDeg: 38.80, LongitudeDeg: -76.97,
	})
	assert.InDelta(t, 136, moved.trueCourse, 0.001)
	assert.InDelta(t, -10.6, moved.variation, 0.001)

	// The new origin is on the localizer's course, abeam the threshold.
	_, left := moved.position(38.80, -76.97)
	assert.InDelta(t, 0, left, 0.01, "the antenna is on the course")
	outbound, _ := moved.position(f.thresholdLat, f.thresholdLon)
	assert.InDelta(t, 0, outbound, 0.01, "the threshold is abeam the origin")
}

// A localizer down the centreline changes nothing.
func TestALocalizerOnTheCentrelineChangesNothing(t *testing.T) {
	f := runwayFinal(47.4)
	moved := f.alongLocalizer(contract.Localizer{Runway: "05", CourseTrueDeg: 47, LatitudeDeg: 43.7, LongitudeDeg: -79.6})
	assert.Equal(t, f, moved)
}

func TestOnlyALocalizerApproachIsFlownOnTheLocalizer(t *testing.T) {
	assert.True(t, flownOnLocalizer(contract.Procedure{Approach: contract.ApproachILS}))
	assert.True(t, flownOnLocalizer(contract.Procedure{Approach: contract.ApproachLDA}))
	assert.False(t, flownOnLocalizer(contract.Procedure{Approach: contract.ApproachRNAV}))
	assert.False(t, flownOnLocalizer(contract.Procedure{Approach: contract.ApproachBackcourse}))
}
