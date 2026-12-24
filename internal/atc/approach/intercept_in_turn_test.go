package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// baseGiven flies an arrival on vectors to four miles beside 08R's final at 210
// knots, where it is given its base.
func baseGiven(t *testing.T, h *scenario.Harness) {
	t.Helper()
	wide := relativeTo(15, -4, trueCourse08R+180, 3000)
	wide.Ownship.GroundspeedKts = 210
	base, err := h.Advance(flown).World(wide).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, base.Transmission)
	require.Contains(t, base.Transmission.Text, "turn right heading three five five")
}

// baseReadBack is an arrival given its base four miles beside 08R's final at
// 210 knots, "turn right heading three five five", and reading it back.
func baseReadBack(t *testing.T) *scenario.Harness {
	t.Helper()
	h := vectorsReadBack(t, relativeTo(-10, -4, trueCourse08R+180, 8000), 2)

	baseGiven(t, h)
	require.NoError(t, h.Played(context.Background()))
	_, err := h.Pilot(context.Background(), "right three five five, test one two three")
	require.NoError(t, err)
	state := approachState(t, h)
	require.True(t, state.Vectoring.Base)
	require.True(t, state.Assigned.ReadBack)
	return h
}

// midTurn is the aircraft still turning onto that base, forty degrees short of
// it, leftNM beside final.
func midTurn(leftNM float64) contract.WorldView {
	world := relativeTo(13, leftNM, trueCourse08R+180+50, 3000)
	world.Ownship.GroundspeedKts = 210
	return world
}

// Into Toronto ACA252's intercept waited sixty-three seconds for the aircraft
// to roll out on its base, and came 2.1 miles beside the localizer (#1208).
// Close enough in that waiting would carry it through final, the intercept is
// said in the turn.
func TestTheInterceptIsSaidInTheBaseTurnWhenWaitingWouldOvershoot(t *testing.T) {
	h := baseReadBack(t)
	turned, err := h.Advance(10*time.Second).World(midTurn(-2.2)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, turned.Transmission, "the intercept, in the turn")
	assert.Contains(t, turned.Transmission.Text, "cleared")
	assert.NotNil(t, approachState(t, h).Approach)
}

// Four miles out there is the room, and the settling holds everything,
// the intercept included, until the aircraft has turned (A22).
func TestTheBaseTurnIsLeftToSettleWhereThereIsRoom(t *testing.T) {
	h := baseReadBack(t)
	held, err := h.Advance(10*time.Second).World(midTurn(-4)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, held.Transmission)
	assert.Nil(t, approachState(t, h).Approach)
}
