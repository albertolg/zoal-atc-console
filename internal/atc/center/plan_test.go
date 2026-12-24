package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func planMark(plan contract.Plan, kind string) (contract.PlanMark, bool) {
	for _, mark := range plan.Marks {
		if mark.Kind == kind {
			return mark, true
		}
	}
	return contract.PlanMark{}, false
}

// Center's top of descent is the plan observe acts on, placed on the arrival
// it measures along: due where "descend via" is given, and gone once it has
// been. Off 08, the descent comes due between 84 and 66 miles east of BOOTH
// (TestAnArrivalIsDescendedViaWhereItHasToStartDown), so from 140 out the top
// of descent is drawn sixty-odd miles ahead, on the way to VITEV.
func TestCentersTopOfDescentIsWhereDescendViaWillBeGiven(t *testing.T) {
	world := eastOfBooth(140, 440)
	h := intoVancouver(t, "08R", world)

	plan, planned, err := h.Plan(context.Background())
	require.NoError(t, err)
	require.True(t, planned)
	tod, found := planMark(plan, "top_of_descent")
	require.True(t, found, "%+v", plan)
	require.NotNil(t, tod.DueInNM)
	assert.Greater(t, *tod.DueInNM, 140.0-84)
	assert.Less(t, *tod.DueInNM, 140.0-66)
	ownshipPosition := world.Ownship.Position()
	assert.InDelta(t, *tod.DueInNM, ownshipPosition.DistanceNM(tod.Point), 1, "drawn that far along the arrival")
	assert.Contains(t, tod.Label, "CANUC7")
	vitev, restricted := planMark(plan, "restriction")
	require.True(t, restricted)
	assert.Equal(t, 19000, vitev.AltitudeFt)
	require.NotEmpty(t, plan.Lines)

	require.NotNil(t, observed(t, h, eastOfBooth(66, 440)))
	plan, _, err = h.Plan(context.Background())
	require.NoError(t, err)
	assert.True(t, plan.IsZero(), "the descent was given; there is nothing left to plan")
}

// An arrival with nothing to descend via is planned to cross the arrival fix
// inside the handoff at the floor: the top of descent and the crossing drawn,
// and both gone once "cross BOOTH at and maintain" has been said.
func TestCentersCrossingRestrictionIsPlannedAtTheFix(t *testing.T) {
	h := intoVancouverOn(t, "26L", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", canucUnrestricted(), eastOfBooth(120, 450))

	plan, _, err := h.Plan(context.Background())
	require.NoError(t, err)
	tod, found := planMark(plan, "top_of_descent")
	require.True(t, found, "%+v", plan)
	require.NotNil(t, tod.DueInNM)
	assert.Greater(t, *tod.DueInNM, 0.0)
	crossing, crosses := planMark(plan, "crossing")
	require.True(t, crosses)
	assert.Equal(t, 10000, crossing.AltitudeFt)
	assert.InDelta(t, canucFixes["BOOTH"].LatitudeDeg, crossing.Point.LatitudeDeg, 1e-6)

	for range 3 {
		_, err := h.World(eastOfBooth(95, 450)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	require.NotNil(t, centerState(t, h).Assigned)
	plan, _, err = h.Plan(context.Background())
	require.NoError(t, err)
	assert.True(t, plan.IsZero())
}

// A position that is not working the aircraft on its channel plans nothing.
func TestCenterPlansNothingForAnAircraftOffItsFrequency(t *testing.T) {
	h := intoVancouver(t, "08R", eastOfBooth(140, 440))
	h.Tune(121500000)
	plan, _, err := h.Plan(context.Background())
	require.NoError(t, err)
	assert.True(t, plan.IsZero())
}
