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
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// flyVectors flies the aircraft on whatever this position last told it, in
// ten-second steps for up to the minutes given: turns at three degrees a
// second, a three-sixty flown round and rolled out on the heading it began
// on, descent at 2,000 feet a minute to the altitude assigned. It returns
// what was said, in order, and stops at the approach clearance.
func flyVectors(t *testing.T, h *scenario.Harness, world contract.WorldView, minutes int) []string {
	t.Helper()
	return flyVectorsAt(t, h, world, minutes, true)
}

// flyVectorsAt is flyVectors for a pilot who comes down when told to, or never does.
func flyVectorsAt(t *testing.T, h *scenario.Harness, world contract.WorldView, minutes int, descends bool) []string {
	t.Helper()
	own := world.Ownship
	heading, target := own.HeadingDeg, own.AltitudeFtMSL
	orbit, orbitTurn := 0, 30.0
	var said []string
	for step := 0; step < minutes*6; step++ {
		turn := math.Mod(heading-own.HeadingDeg+540, 360) - 180
		turn = math.Max(-30, math.Min(30, turn))
		if orbit > 0 {
			orbit--
			turn = orbitTurn
		}
		own = flyTenSeconds(own, turn, target)
		world.Ownship = own
		heard, err := h.Advance(10*time.Second).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if heard.Transmission == nil {
			continue
		}
		require.NoError(t, h.Played(context.Background()))
		said = append(said, heard.Transmission.Text)
		state := approachState(t, h)
		switch {
		case state.Approach != nil:
			return said
		case state.Assigned != nil && state.Assigned.Orbit:
			orbit, orbitTurn = 12, 30
			if strings.Contains(heard.Transmission.Text, "left") {
				orbitTurn = -30
			}
		case state.Assigned != nil:
			if state.Assigned.HeadingTrueDeg > 0 {
				heading = state.Assigned.HeadingTrueDeg
			}
			if descends && state.Assigned.AltitudeFt > 0 {
				target = float64(state.Assigned.AltitudeFt)
			}
		}
	}
	return said
}

// An arrival already further out than the downwind is given a base, and a
// three-sixty for the height. Sent in toward the point the downwind turns in
// at, it would lose the miles it needs to come down in.
func TestAnArrivalPastTheDownwindIsGivenABaseNotSentIn(t *testing.T) {
	start := relativeTo(21, 13, trueCourse08R+33, 11100)
	start.Ownship.GroundspeedKts = 320
	h := vectoring(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, start)

	said := flyVectors(t, h, start, 14)
	require.NotEmpty(t, said)
	assert.Contains(t, said[0], "turn right heading one seven five", "a base, square to final: %q", said)
	require.Greater(t, len(said), 1)
	assert.Contains(t, said[1], "three-sixty", "the height lost where it is, not by turning it back out: %q", said)
	assert.Contains(t, said[len(said)-1], "cleared ILS runway zero eight right approach", "%q", said)
	// Five, and the speed for the turn at 320 knots.
	assert.LessOrEqual(t, len(said), 6, "%q", said)
}

// An extension begun with no room to lose the height in before the last base is
// only a turn away and a turn back, so the three-sixty is given instead. Where
// the descent on the way to the join leaves little enough that one extension
// does cover it, it is flown once: out, a base, and the turn in, never out
// again.
func TestNoExtensionWithoutTheRoomToComeDownIn(t *testing.T) {
	for _, start := range []contract.WorldView{
		relativeTo(30, 15, trueCourse08R+33, 13000),
		relativeTo(24, -10, trueCourse08R-40, 9000),
	} {
		start.Ownship.GroundspeedKts = 320
		h := vectoring(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, start)

		said := flyVectors(t, h, start, 14)
		require.NotEmpty(t, said)
		out := 0
		for _, line := range said {
			if strings.Contains(line, "two eight five") || strings.Contains(line, "two four five") {
				out++
			}
		}
		assert.LessOrEqual(t, out, 1, "turned away and back: %q", said)
		assert.LessOrEqual(t, len(said), 5, "%q", said)
		assert.Contains(t, said[len(said)-1], "cleared ILS runway zero eight right approach", "%q", said)
	}
}
