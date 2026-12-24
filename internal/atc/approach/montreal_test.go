package approach_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Montreal on 22 November ACA4096 flew its downwind 4.8 miles beside the
// 24R final rather than 4, and in the last three miles before the base was
// turned 075, 080 and 085, each said as the last was read back, because the
// bearing to the turn-in point swings faster the closer it is (A57). A downwind
// a few tenths of a mile wide is flown on to the base and turned there.
func TestADownwindALittleWideIsFlownToTheBaseWithoutCorrections(t *testing.T) {
	h := vectorsReadBack(t, relativeTo(-10, 4, 250, 8000), 1)

	downwind := math.Mod(trueCourse08R+180, 360)
	var headings []string
	for out := 2.0; out <= 16; out += 0.5 {
		// Eight seconds a report, as the console sees them at 220 knots.
		result, err := h.Advance(8*time.Second).World(relativeTo(out, 4.8, downwind, 3000)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil && strings.Contains(result.Transmission.Text, "heading") {
			headings = append(headings, result.Transmission.Text)
			if approachState(t, h).Vectoring.Base {
				break
			}
		}
	}
	require.Len(t, headings, 1, "one heading, the base: %v", headings)
	assert.True(t, approachState(t, h).Vectoring.Base)
	assert.Zero(t, approachState(t, h).Vectoring.Corrections)
}

// A heading just given is judged by where it takes the aircraft, not by the
// heading it is still turning from: a downwind flown down the centreline, four
// miles inside its line and far from the turn-in point, is corrected once, and
// the correction is not itself corrected while the aircraft turns to it, though
// the bearing to the point has swung past the next five degrees (A57).
func TestACorrectedDownwindIsNotCorrectedAgainWhileItTurns(t *testing.T) {
	h := vectorsReadBack(t, relativeTo(-10, 4, 250, 8000), 2)

	downwind := math.Mod(trueCourse08R+180, 360)
	corrected, err := h.Advance(flown).World(relativeTo(2, 0, downwind, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, corrected.Transmission)
	assert.Contains(t, corrected.Transmission.Text, "turn right heading")
	_, err = h.Pilot(context.Background(), "right heading, test one two three")
	require.NoError(t, err)

	for _, out := range []float64{3.5, 4.5, 5.5} {
		// Still pointing down the old line, the turn barely begun.
		result, err := h.Advance(15*time.Second).World(relativeTo(out, 0, downwind, 3000)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "heading")
		}
	}
	assert.EqualValues(t, 1, approachState(t, h).Vectoring.Corrections)
}

// departing is an aircraft climbing out, flying a track, at a climb rate.
func departing(view contract.WorldView, id string, outboundNM, leftNM, trackDeg, altitudeFt, climbFpm float64) contract.WorldView {
	view = withArrival(view, id, outboundNM, leftNM, trackDeg, altitudeFt)
	view.Tracks[len(view.Tracks)-1].VerticalSpeedFpm = climbFpm
	return view
}

// Into Montreal AC1978, an A319 departing at 2,000 feet a minute, flew out 1.5
// miles beside the extended centreline and was taken for the arrival ahead of
// ACA4096 on its downwind, which was slowed to two one zero for it (A58).
// Climbing, it is not landing ahead of anybody.
func TestAClimbingDepartureIsNotTheArrivalAhead(t *testing.T) {
	downwind := math.Mod(trueCourse08R+180, 360)
	h := vectoringWith(t, requestingTheILS(),
		departing(flying(relativeTo(8, 4.8, downwind, 3000), "A319", 250), "out", 12, 4.5, downwind, 5600, 2000),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// And with no climb rate reported, an aircraft flying away a mile and a half
// beside the extended centreline is departing or going round: a downwind is
// flown further out than that (A58).
func TestAnAircraftFlyingAwayOnTheCentrelineIsNotOnADownwind(t *testing.T) {
	downwind := math.Mod(trueCourse08R+180, 360)
	h := vectoringWith(t, requestingTheILS(),
		withArrival(flying(relativeTo(8, 4.8, downwind, 3000), "A319", 250), "out", 16.7, 1.5, downwind+18, 5600),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "speed")
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// A speed given for the sequence stands: forty seconds after "reduce speed to
// two one zero" ACA4096 heard "resume normal speed", because the aircraft it
// had been slowed for had dropped out of the picture of the sequence (A58,
// 5-7-1). On vectors it is not ended at all before the approach clearance.
func TestASequenceSpeedIsNotEndedTheMomentItWasGiven(t *testing.T) {
	downwind := math.Mod(trueCourse08R+180, 360)
	ownship := func() contract.WorldView { return flying(relativeTo(5, 4, downwind, 3000), "A319", 210) }
	model := &speaking{turns: append(requestingTheILS().turns, judgementStub{Intent: "readback", Confidence: 0.95})}
	h := vectoringWith(t, model,
		withArrival(flying(relativeTo(5, 4, downwind, 3000), "A319", 250), "base", 12, -5, 9, 3000),
		nil, characteristics(), ils08R)

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "reduce speed to two one zero")
	_, err = h.Pilot(context.Background(), "heading, two one zero, test one two three")
	require.NoError(t, err)

	// The one ahead gone from the picture forty seconds later.
	early, err := h.Advance(40*time.Second).World(ownship()).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if early.Transmission != nil {
		assert.NotContains(t, early.Transmission.Text, "resume")
	}
	assert.Equal(t, 210, approachState(t, h).SpeedKts)

	// And on vectors it stands after that too: ended on the downwind, it
	// leaves the aircraft too fast for its base (#1111).
	later, err := h.Advance(2*time.Minute).World(ownship()).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if later.Transmission != nil {
		assert.NotContains(t, later.Transmission.Text, "resume")
	}
	assert.Equal(t, 210, approachState(t, h).SpeedKts)
}
