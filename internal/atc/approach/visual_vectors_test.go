package approach_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// Into Minneapolis on 2 December ACA252, vectored for the visual and on the
// downwind heading, reported the field in sight and was cleared for the visual
// at once. The clearance ended the vectors, the aircraft was on no final for
// Tower to be handed it on, and nothing more was said by Approach or Tower
// (A82). The report is acknowledged, the vectors carry on, the visual is
// cleared with the turn onto final, and the aircraft goes to Tower on it.
func TestAFieldReportedOnTheDownwindIsClearedWithTheTurnOntoFinal(t *testing.T) {
	world := relativeTo(-10, 6, trueCourse08R, 5000)
	world.Ownship.GroundspeedKts = 210
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}},
	}}, world)
	require.Contains(t, pilotSays(t, h, "approach, test one two three with you"), "Expect visual approach")

	own := world.Ownship
	heading, target := own.HeadingDeg, own.AltitudeFtMSL
	reported, cleared, handed := false, "", false
	var said []string
	for step := 0; step < 14*6 && !handed; step++ {
		var heard atcruntime.Result
		world, heard = tenSecondsOn(t, h, world, heading, target)
		own = world.Ownship
		if heard.Transmission != nil {
			require.NoError(t, h.Played(context.Background()))
			text := heard.Transmission.Text
			said = append(said, text)
			switch {
			case strings.Contains(text, "contact Tower"):
				handed = true
			case strings.Contains(text, "cleared visual approach"):
				cleared = text
				_, err := h.Pilot(context.Background(), "cleared visual approach runway zero eight right")
				require.NoError(t, err)
			}
		}
		state := approachState(t, h)
		if state.Assigned != nil && state.Assigned.HeadingTrueDeg > 0 && state.Approach == nil {
			heading = state.Assigned.HeadingTrueDeg
		}
		if state.Assigned != nil && state.Assigned.AltitudeFt > 0 {
			target = float64(state.Assigned.AltitudeFt)
		}
		if cleared != "" {
			// Cleared to join, the pilot flies the final.
			if _, left := besideFinal(own); math.Abs(left) < 0.3 {
				heading = trueCourse08R
			}
		}

		// On the downwind, flying away from the field, the pilot sees it.
		if !reported && state.Vectoring != nil && step >= 3 &&
			math.Abs(math.Mod(own.HeadingDeg-trueCourse08R+540, 360)-180) > 120 {
			reported = true
			text := pilotSays(t, h, "field in sight")
			assert.NotContains(t, text, "cleared visual", "cleared on the downwind, with the vectors ended")
			assert.Contains(t, text, "expect visual approach runway zero eight right")
			after := approachState(t, h)
			assert.True(t, after.FieldInSight)
			assert.NotNil(t, after.Vectoring, "the vectors stopped with the report")
		}
	}
	require.True(t, reported, "never on a downwind to report the field from: %q", said)
	require.NotEmpty(t, cleared, "the visual was never cleared: %q", said)
	assert.Regexp(t, `turn (left|right) heading [a-z ]+, cleared visual approach runway zero eight right`, cleared)
	assert.True(t, handed, "never handed to Tower: %q", said)
}
