package approach_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Miami AC21 was eight miles out on the centreline flying away from the
// field, asked to be turned for final, and was cleared with an intercept from
// the north that its turn could not fly (A14). An aircraft pointed away is not
// positioned to join, however close to final it is: it is vectored out to
// where it turns in.
func TestAnAircraftFlyingAwayIsNotTurnedOnAndCleared(t *testing.T) {
	away := math.Mod(trueCourse08R+160, 360)
	h := vectoring(t, requestingTheILS(), relativeTo(8, 0.75, away, 3000))

	result, err := h.Pilot(context.Background(), "request turn for final")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared")
	assert.Contains(t, result.Transmission.Text, "vectors ILS runway zero eight right approach")
	assert.Nil(t, approachState(t, h).Approach)
	require.NotNil(t, approachState(t, h).Vectoring)
}

// The downwind is kept on its way to the turn-in point. Into Miami the vector
// was given once, the aircraft rolled onto it late and tracked a mile off the
// centreline instead of four, and nobody said anything (A15).
func TestADownwindThatHasDriftedIsGivenANewHeading(t *testing.T) {
	h := vectorsReadBack(t, relativeTo(-10, 4, 250, 8000), 1)

	// Six miles out, a mile left of final, flying the downwind's reciprocal
	// of the course: the turn-in point is three miles further left than it is
	// going.
	drifted := relativeTo(6, 1, math.Mod(trueCourse08R+180, 360), 3000)
	result, err := h.World(drifted).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "turn right heading")
	assert.Equal(t, 0, approachState(t, h).Assigned.HeadingDeg%5)
	assert.EqualValues(t, 1, approachState(t, h).Vectoring.Corrections)
}
