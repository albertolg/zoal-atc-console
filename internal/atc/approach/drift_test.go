package approach_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// tracking is an aircraft the radar sees moving along a track over the ground
// that is not its heading.
func tracking(world contract.WorldView, trackDeg float64) contract.WorldView {
	world.Ownship.GroundTrackDeg = math.Mod(trackDeg+360, 360)
	world.Ownship.GroundTrackKnown = true
	return world
}

// startingVectors is the first vector an arrival hears, from where it is.
func startingVectors(t *testing.T, world contract.WorldView) approachHeading {
	t.Helper()
	h := vectoring(t, requestingTheILS(), world)
	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return approachHeading(approachState(t, h).Assigned.HeadingDeg)
}

type approachHeading int

// A radar controller gives the heading that makes good the track, the drift
// taken off: an aircraft set ten degrees to the left of its heading by the
// wind is given a heading ten degrees further right than one in still air
// (#1112).
func TestTheDownwindHeadingAllowsForTheDrift(t *testing.T) {
	still := relativeTo(-10, -4, trueCourse08R+180, 8000)
	calm := startingVectors(t, still)
	drifting := startingVectors(t, tracking(still, trueCourse08R+180-10))
	assert.Equal(t, int(calm)+10, int(drifting), "still air %03d, drifting %03d", calm, drifting)
}

// And a downwind on its line by heading, but carried in toward final by the
// wind, is corrected: by heading it arrives where it should, by track two
// miles inside (A65, #1112). Without the track there is nothing to correct.
func TestADownwindCarriedInByTheWindIsCorrected(t *testing.T) {
	for _, radar := range []bool{false, true} {
		h := vectorsReadBack(t, relativeTo(-10, -4, trueCourse08R+180, 8000), 1)

		downwind := relativeTo(0, -4, trueCourse08R+180, 3000)
		if radar {
			// Carried two miles in over the twelve to the turn-in point.
			downwind = tracking(downwind, trueCourse08R+180+math.Atan2(2.5, 12)*180/math.Pi)
		}
		result, err := h.Advance(flown).World(downwind).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if !radar {
			if result.Transmission != nil {
				assert.NotContains(t, result.Transmission.Text, "heading")
			}
			continue
		}
		require.NotNil(t, result.Transmission)
		assert.Contains(t, result.Transmission.Text, "turn left heading", "out, against the wind")
	}
}
