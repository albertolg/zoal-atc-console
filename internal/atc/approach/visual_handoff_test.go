package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Santa Ana on 28 November SKW3911 was cleared for the visual to 20R from
// seventeen miles west-southwest and handed to Tower ten miles west of the
// field, heading 061 for a join point north of it: inside ten miles, and on
// no final. Tower then cleared it to land from nine miles out (T47, A68). A
// visual approach is handed over once the aircraft is on its final or turning
// onto it, the way an instrument approach already was.
func TestAVisualArrivalIsHandedToTowerOnItsFinalNotOnTheWayThere(t *testing.T) {
	cases := []struct {
		name  string
		where func() (float64, float64, float64)
		hand  bool
	}{
		// Eight and a half miles north of the field and short of the
		// threshold, crossing toward a join point on the final: SKW3911.
		{"beside the field, short of the threshold", func() (float64, float64, float64) {
			return -2, 8.5, 60
		}, false},
		// Five miles out, two and a half left of the centreline, turned in
		// toward it: a base leg.
		{"on base, turning in", func() (float64, float64, float64) {
			return 5, 2.5, trueCourse08R + 90
		}, true},
		{"on final", func() (float64, float64, float64) {
			return 7, 0.3, trueCourse08R
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start := relativeTo(14, 9, trueCourse08R+180, 4000)
			start.Ownship.GroundspeedKts = 210
			h := atAUSField(t, &speaking{turns: []judgementStub{
				{Intent: "check_in", Confidence: 0.95},
				{Intent: "field_in_sight", Confidence: 0.95},
				{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}},
			}}, start)
			pilotSays(t, h, "approach, test one two three with you")
			require.Contains(t, pilotSays(t, h, "field in sight"), "cleared visual approach runway zero eight right")
			_, err := h.Pilot(context.Background(), "cleared visual approach runway zero eight right")
			require.NoError(t, err)
			require.True(t, approachState(t, h).Approach.ReadBack)

			outbound, left, heading := c.where()
			result, err := h.Advance(flown).World(relativeTo(outbound, left, heading, 3000)).
				WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			handed := result.Transmission != nil && strings.Contains(result.Transmission.Text, "contact Tower")
			assert.Equal(t, c.hand, handed, "transmission %+v", result.Transmission)
		})
	}
}
