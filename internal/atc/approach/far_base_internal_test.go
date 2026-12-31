package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// ATN3391 called in 21 miles east of the finals to Denver at 14,600 feet, already past where
// the downwind turns, so its first vector was a base. It was brought down to 10,000 with it,
// the level of AAL2762 and SWA4569, and came within a quarter of a mile of SWA4569 (kden/13).
func TestABaseGivenFarFromTheFinalWaitsAtALevelOfItsOwn(t *testing.T) {
	down := func(longitude float64) int {
		a := sectored(39.549428, longitude, 14600, 272.1, 266.3)
		a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 10000, Base: true}
		a.near("AAL2762", 39.515778, -104.392660, 10000)
		a.near("SWA4569", 39.621052, -104.520251, 10000)
		return a.m.separatedDescent(t.Context(), &recorder{}, a.state, a.input, a.finalTo(t, "35R"), 272, 9000, 0)
	}
	assert.Equal(t, 11000, down(-104.300511), "sixteen miles beside the final")
	assert.Equal(t, 9000, down(-104.50), "near the final it comes down")
}
