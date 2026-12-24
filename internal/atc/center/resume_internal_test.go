package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A heading is said digit by digit and always three digits, because "two seven
// zero" is a heading and "twenty seven" is not one.

func TestAHeadingIsSaidThreeDigitsAtATime(t *testing.T) {
	for degrees, want := range map[int]string{
		0: "three six zero", 360: "three six zero", 5: "zero zero five",
		90: "zero niner zero", 270: "two seven zero", 45: "zero four five",
	} {
		assert.Equal(t, want, spokenHeading(degrees), "%d degrees", degrees)
	}
}

// A heading a pilot said is one they are flying, and only one: a transcriber
// that wrote "two seven zero" is a heading, and "zero nine zero" is the same
// heading written the long way round. Anything else is not a heading.
func TestAHeadingAPilotSaidIsAHeadingOnlyWhereItIsOne(t *testing.T) {
	for said, want := range map[string]int{
		"270": 270, " 090 ": 90, "360": 360, "005": 5,
	} {
		heading, ok := reportedHeading(said)
		assert.True(t, ok, said)
		assert.Equal(t, want, heading, said)
	}
	for _, said := range []string{"", "zero seven zero", "0", "361", "-90", "one eight zero"} {
		_, ok := reportedHeading(said)
		assert.False(t, ok, said)
	}
}
