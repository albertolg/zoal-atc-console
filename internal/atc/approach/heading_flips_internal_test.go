package approach

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An arrival alone in the sky was given 045, 040 and 045 on one downwind: the way to the
// turn-in point hovered about the middle of two headings.
func TestADownwindIsNotGivenTheNextHeading(t *testing.T) {
	for _, off := range []int{-15, -10, -5, 0, 5, 10, 15} {
		a := ohareArrival(-10, 8, 90, 5000)
		field, issue := a.m.field(t.Context(), a.input)
		require.Empty(t, issue)
		f, drawn := a.m.finalFor(t.Context(), a.input, "28C", field.Approaches("28C")[0])
		require.True(t, drawn)
		wanted := f.assignedHeading(f.downwindHeading(a.input.World.Ownship))
		given := (wanted+off+359)%360 + 1
		heading := math.Mod(float64(given)+f.trueCourse-float64(f.magnetic(f.trueCourse))+360, 360)
		own := &a.input.World.Ownship
		own.HeadingDeg, own.GroundTrackDeg = heading, heading
		a.told(Assignment{HeadingDeg: given, HeadingTrueDeg: heading})
		_, said, err := a.m.towardGate(t.Context(), &recorder{}, a.state, a.input, f, *a.state.Vectoring)
		require.NoError(t, err)
		assert.Equal(t, math.Abs(float64(off)) >= 10, said, "%d degrees off", off)
	}
}
