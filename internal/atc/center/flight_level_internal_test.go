package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The model may write a flight level bare ("150") or a thousand times over
// ("150000"). Both are that flight level, and a height in feet is itself.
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
