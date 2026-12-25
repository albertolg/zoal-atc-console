package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A heading is said digit by digit and always as three digits, with north as
// three six zero.

func TestAHeadingIsSaidThreeDigitsAtATime(t *testing.T) {
	for degrees, want := range map[int]string{
		0: "three six zero", 360: "three six zero", 5: "zero zero five",
		90: "zero niner zero", 270: "two seven zero", 45: "zero four five",
	} {
		assert.Equal(t, want, spokenHeading(degrees), "%d degrees", degrees)
	}
}

// A reported heading is read with or without its leading zeros and surrounding
// spaces, and anything else is not a heading.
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
