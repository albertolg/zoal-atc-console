package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Out of Hanoi "climb, flight level, 150" came back from the judge as 150000
// feet and was refused as no altitude (C69). A flight level written bare or a
// thousand times over is still that flight level; a height in feet is itself.
func TestAFlightLevelIsReadHoweverTheSlotWroteIt(t *testing.T) {
	for spoken, want := range map[string]int{
		"15000": 15000, "150": 15000, "150000": 15000,
		"380": 38000, "380000": 38000, "12000": 12000, "5000": 5000,
	} {
		got, ok := requestedAltitude(spoken)
		assert.True(t, ok, spoken)
		assert.Equal(t, want, got, spoken)
	}
	for _, spoken := range []string{"", "999999", "61000", "12345"} {
		_, ok := requestedAltitude(spoken)
		assert.False(t, ok, spoken)
	}
}
