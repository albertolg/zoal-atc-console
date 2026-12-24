package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into San Diego on 30 November SWA352 and UAL1940 were each cleared for the
// visual on reporting the field, with the other a mile away on the same
// final, and Tower sent one or the other round five times in twenty minutes
// (A79). A visual cleared on the field alone leaves the separation from the
// arrival ahead with the controller (FAA JO 7110.65 7-4-3 c), so it waits for
// the gap.
func TestAVisualIsNotClearedOntoTheArrivalAhead(t *testing.T) {
	start := relativeTo(8, 0.3, trueCourse08R, 3000)
	start.Ownship.GroundspeedKts = 160
	start.Tracks = []contract.Track{arrivalOnFinal("A21N", 7, 2600)}
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")

	text := pilotSays(t, h, "field in sight")
	assert.NotContains(t, text, "cleared visual approach")
	state := approachState(t, h)
	if state.Approach != nil {
		assert.NotEqual(t, "visual", state.Approach.Kind, "%q", text)
	}
	assert.True(t, state.FieldInSight, "the report is kept for when the gap is there")

	// The arrival ahead lands on; the visual follows once it is far enough.
	world := relativeTo(6.5, 0.2, trueCourse08R, 2500)
	world.Tracks = []contract.Track{arrivalOnFinal("A21N", 1.5, 600)}
	result, err := h.Advance(time.Minute).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared visual approach runway zero eight right.", result.Transmission.Text)
}

// With nobody near, the same report is the visual at once.
func TestAVisualIsClearedWithTheArrivalAheadFarEnoughAway(t *testing.T) {
	start := relativeTo(8, 0.3, trueCourse08R, 3000)
	start.Ownship.GroundspeedKts = 160
	start.Tracks = []contract.Track{arrivalOnFinal("A21N", 2, 800)}
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")

	assert.Contains(t, pilotSays(t, h, "field in sight"), "cleared visual approach runway zero eight right")
}

// Climbing out over the runway from a missed approach the field is in sight
// and the aircraft is going away from it: the visual waits for the vectors
// round, and the report from before the missed approach does not stand for
// the next one (A79).
func TestNoVisualIsClearedClimbingOutOfAMissedApproach(t *testing.T) {
	start := relativeTo(4, 0, trueCourse08R, 2000)
	start.Ownship.GroundspeedKts = 150
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
		{Intent: "missed_approach", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")
	require.Contains(t, pilotSays(t, h, "field in sight"), "cleared visual approach")
	require.NoError(t, h.Played(context.Background()))

	h.World(relativeTo(-0.5, 0, trueCourse08R, 600))
	pilotSays(t, h, "missed approach")
	assert.False(t, approachState(t, h).FieldInSight, "the field was in sight for the approach that is over")

	text := pilotSays(t, h, "field in sight")
	assert.NotContains(t, text, "cleared visual approach")
}
