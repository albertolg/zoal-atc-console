package ground_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// At a simulated Denver 19 aircraft were taxied to 34L by Whiskey Bravo and Delta two, past
// the south end of 34R and through its hold line, to save about fifty metres on Whiskey
// Alpha, which has nothing to stop for and had nobody on it. The first four waited one to
// eight minutes there for Tower. These stood at the line until the flight ended.
func TestATaxiGoesAFewMetresFartherRatherThanStopAtARunway(t *testing.T) {
	for callsign, at := range map[string][3]float64{
		"SKW5686": {39.860138, -104.68034, 270.5},
		"SKW3876": {39.864771, -104.677114, 270.5},
		"FFT2797": {39.860071, -104.670627, 270.5},
	} {
		t.Run(callsign, func(t *testing.T) {
			inUse := "34R"
			h := denverFor(t, callsign, "runway 34L", &inUse, newAuthority())
			taxi := issuedTaxi(t, h, standing(at[0], at[1], at[2]))
			require.True(t, taxi.DestinationRunway)
			assert.NotContains(t, taxi.Path, "n161", "past the end of 34R")
			assert.Equal(t, "n168", taxi.DestinationNode)
			assert.Equal(t, "34L", taxi.HoldShort)
			assert.Empty(t, taxi.HoldLine)
		})
	}
}
