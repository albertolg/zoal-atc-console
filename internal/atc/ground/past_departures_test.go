package ground_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// At a simulated O'Hare GJS4613 taxied to 22L by November and Victor six: over a hold line beside
// the end of 28R, and through the one 28R's departures leave from. UAL723 was sent to that second
// line. The two stood facing each other, and 28R stood still for the rest of the run. These are
// GJS4613's positions when it was given its taxi and as it came to November. Yankee and Victor
// lead there as well, over neither line.
func TestATaxiKeepsOffTheLinesARunwayIsOnlyPassedBy(t *testing.T) {
	for name, at := range map[string][3]float64{"given its taxi": {41.973114, -87.901881, 180}, "on November": {41.970226, -87.888477, 90}} {
		t.Run(name, func(t *testing.T) {
			h := ohareTaxi(t, newAuthority(), "GJS4613")
			taxi := issuedTaxi(t, h, standing(at[0], at[1], at[2]))
			assert.Subset(t, taxi.Path, []string{"n706", "n707", "n232", "n227", "n228", "n230"})
			assert.NotContains(t, taxi.Path, "n708")
			assert.NotContains(t, taxi.Path, "n229", "where 28R's departures stand")
			assert.Equal(t, "22L", taxi.HoldShort)
		})
	}
}
