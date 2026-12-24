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

// besideOnFinal is this aircraft on the 08R final with a B738 half a mile ahead
// and below it, landing too.
func besideOnFinal(outNM, altitudeFt, trafficFt float64) contract.WorldView {
	return trafficAt(relativeTo(outNM, 0, trueCourse08R, altitudeFt), trueCourse08R, 0.4, trafficFt, trueCourse08R)
}

func onTheILS(t *testing.T) *scenario.Harness {
	t.Helper()
	h := vectoring(t, requestingTheILS(), relativeTo(17, -3, 99, 4000))
	cleared, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.Contains(t, cleared.Transmission.Text, "cleared ILS")
	return h
}

// Into Los Angeles on 8 December the climb was given with the approach
// clearance still standing, and neither aircraft climbed (A85).
func TestAClimbAwayFromTrafficCancelsTheApproach(t *testing.T) {
	ctx := context.Background()
	h := onTheILS(t)

	alert, err := h.Advance(flown).World(besideOnFinal(14, 4400, 3700)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission, alert.NoActionReason)
	assert.Contains(t, alert.Transmission.Text, "traffic alert")
	assert.Contains(t, alert.Transmission.Text, "climb and maintain five thousand immediately, cancel approach clearance.")
	require.Len(t, alert.Transmission.Elements, 2)
	assert.Equal(t, contract.ElementCancelApproach, alert.Transmission.Elements[0].Kind, "before the level")
	assert.Equal(t, contract.ElementClimb, alert.Transmission.Elements[1].Kind)
	state := approachState(t, h)
	assert.Nil(t, state.Approach)
	assert.True(t, state.BrokenOff)
	require.NoError(t, h.Played(ctx))

	// Still climbing: not cleared back down into it.
	climbing, err := h.Advance(40*time.Second).World(besideOnFinal(12, 4500, 3300)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, climbing.Transmission)
	assert.Equal(t, "approach_climbing_away_from_traffic", climbing.NoActionReason)

	// There, with the traffic still on the final ahead: taken round.
	round, err := h.Advance(20*time.Second).World(besideOnFinal(11, 5000, 3000)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, round.Transmission, round.NoActionReason)
	assert.Contains(t, round.Transmission.Text, "heading")
	assert.Contains(t, round.Transmission.Text, "vectors ILS runway zero eight right approach")
	assert.NotContains(t, round.Transmission.Text, "cleared")
	state = approachState(t, h)
	assert.False(t, state.BrokenOff)
	assert.NotNil(t, state.Vectoring)
}

// An alert the cockpit never flew does not leave the aircraft unworked.
func TestABrokenOffArrivalThatNeverClimbsIsWorkedAgain(t *testing.T) {
	ctx := context.Background()
	h := onTheILS(t)
	_, err := h.Advance(flown).World(besideOnFinal(14, 4400, 3700)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.True(t, approachState(t, h).BrokenOff)

	again, err := h.Advance(flown).World(besideOnFinal(10, 3500, 3000)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission, again.NoActionReason)
	assert.False(t, approachState(t, h).BrokenOff)
}

func TestAnEmergencyKeepsItsApproachWithTrafficBelow(t *testing.T) {
	ctx := context.Background()
	model := requestingTheILS()
	model.turns = append(model.turns, judgementStub{Intent: "urgency", Confidence: 0.95, Slots: map[string]string{"problem": "sick passenger"}})
	h := vectoring(t, model, relativeTo(17, -3, 99, 4000))
	_, err := h.Pilot(ctx, "request the ILS runway zero eight right")
	require.NoError(t, err)
	_, err = h.Pilot(ctx, "pan pan, sick passenger")
	require.NoError(t, err)
	state := approachState(t, h)
	require.NotNil(t, state.Emergency)
	require.NotNil(t, state.Approach)

	alert, err := h.Advance(flown).World(besideOnFinal(14, 4400, 3700)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission, alert.NoActionReason)
	assert.NotContains(t, alert.Transmission.Text, "climb")
	assert.NotNil(t, approachState(t, h).Approach)
}
