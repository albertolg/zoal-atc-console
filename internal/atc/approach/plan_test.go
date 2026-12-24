package approach_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// onFinal is where a point is relative to 08R's final: miles out along the
// extended centreline and miles to the left of it, the inverse of relativeTo.
func onFinal(point geo.Point) (outboundNM, leftNM float64) {
	unitEast, unitNorth := math.Sin(trueCourse08R*math.Pi/180), math.Cos(trueCourse08R*math.Pi/180)
	north := (point.LatitudeDeg - threshold08R.LatitudeDeg) * 60
	east := (point.LongitudeDeg - threshold08R.LongitudeDeg) * 60 * math.Cos(threshold08R.LatitudeDeg*math.Pi/180)
	return -(east*unitEast + north*unitNorth), unitEast*north - unitNorth*east
}

func planned(plan contract.Plan, kind string) (contract.PlanMark, bool) {
	for _, mark := range plan.Marks {
		if mark.Kind == kind {
			return mark, true
		}
	}
	return contract.PlanMark{}, false
}

// Vectoring an arrival for the ILS, Approach's plan is the pattern
// turnOntoFinal flies it round: the downwind's end four miles beside final on
// the aircraft's side, at least the twelve-mile gate out and further while it
// is high, and the join on the centreline inside it. Once it is cleared there
// is nothing left to plan.
func TestApproachPlansTheDownwindBaseAndJoin(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Vectoring)

	plan, isPlanned, err := h.Plan(context.Background())
	require.NoError(t, err)
	require.True(t, isPlanned)
	base, found := planned(plan, "turn_base")
	require.True(t, found, "%+v", plan)
	out, left := onFinal(base.Point)
	assert.GreaterOrEqual(t, out, 12.0-0.1, "never inside the gate")
	assert.InDelta(t, 4, left, 0.1, "the downwind runs four miles beside final, on the aircraft's side")
	join, joins := planned(plan, "join")
	require.True(t, joins)
	joinOut, joinLeft := onFinal(join.Point)
	assert.InDelta(t, 0, joinLeft, 0.05)
	assert.Less(t, joinOut, out)
	assert.Equal(t, 3000, join.AltitudeFt, "joined at the published intercept altitude")

	low := approachPlanAt(t, h, relativeTo(-10, 4, 250, 3000))
	lowBase, _ := planned(low, "turn_base")
	lowOut, _ := onFinal(lowBase.Point)
	assert.LessOrEqual(t, lowOut, out, "the turn in comes in as the aircraft comes down")

	_, err = h.Advance(flown).World(relativeTo(15, 4, 279, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, err = h.Advance(flown).World(relativeTo(15, 2, trueCourse08R+90, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Approach)
	cleared, _, err := h.Plan(context.Background())
	require.NoError(t, err)
	assert.True(t, cleared.IsZero())
}

func approachPlanAt(t *testing.T, h *scenario.Harness, world contract.WorldView) contract.Plan {
	t.Helper()
	plan, _, err := h.World(world).Plan(context.Background())
	require.NoError(t, err)
	return plan
}

// A turn with no position for the aircraft plans nothing, rather than a
// pattern from 0,0 the runtime refuses: into Toronto on 29 November every
// such turn logged "plan line pattern runs through nowhere".
func TestApproachPlansNothingWithoutAPosition(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Vectoring)

	h.World(contract.WorldView{})
	plan, _, err := h.Plan(context.Background())
	require.NoError(t, err)
	assert.Empty(t, plan.Lines)
	require.NoError(t, plan.Validate())
}
