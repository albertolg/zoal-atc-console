package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// canucUnrestricted is CANUC7 with nothing published on it, the way O'Hare's
// WYNDE3 is: a route with no altitudes to descend via.
func canucUnrestricted() contract.Airport {
	field := vancouver
	star := canuc7
	star.Segments = nil
	for _, segment := range canuc7.Segments {
		legs := make([]contract.ProcedureLeg, len(segment.Legs))
		for i, leg := range segment.Legs {
			leg.AltitudeFt, leg.AltitudeRule = 0, ""
			legs[i] = leg
		}
		segment.Legs = legs
		star.Segments = append(star.Segments, segment)
	}
	field.Procedures = []contract.Procedure{star}
	return field
}

// Into Chicago on WYNDE3 the descent was "descend and maintain one zero
// thousand" ninety miles out, planned to reach ten thousand at the airport,
// and the aircraft reached Approach at FL245 (C52). An arrival with nothing
// published to descend via is given its descent as a crossing restriction at
// the arrival fix inside the handoff, planned along the track to it (FAA JO
// 7110.65 4-5-7c).
func TestAnUnrestrictedArrivalIsGivenACrossingRestriction(t *testing.T) {
	h := intoVancouverOn(t, "26L", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", canucUnrestricted(), eastOfBooth(120, 450))

	far, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if far.Transmission != nil {
		assert.NotContains(t, far.Transmission.Text, "maintain", "a hundred and twenty miles from BOOTH is before the descent")
	}

	var crossing *contract.Transmission
	for tick := 0; tick < 3 && crossing == nil; tick++ {
		result, err := h.World(eastOfBooth(95, 450)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil && result.Transmission.Category == contract.CategoryInstruction {
			crossing = result.Transmission
		}
	}
	require.NotNil(t, crossing)
	assert.Equal(t, "TEST123, cross BOOTH at and maintain one zero thousand.", crossing.Text)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, "BOOTH", centerState(t, h).Assigned.Crossing)
}

// Into Chicago on 28 November ACA252 reached Chicago Center at FL379, about
// eighteen miles from WYNDE, and was told "cross WYNDE at and maintain one zero
// thousand": 28,000 feet in eighteen miles, which nothing flies. A crossing
// restriction is a plan the pilot can meet (FAA JO 7110.65 4-5-7c). One the
// aircraft is already too late for is not given; the descent is, plainly, and
// the aircraft is handed over high rather than told to do the impossible (C93).
func TestACrossingTooLateToMeetIsAPlainDescent(t *testing.T) {
	h := intoVancouverOn(t, "26L", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", canucUnrestricted(), eastOfBooth(30, 450))

	var descent *contract.Transmission
	for tick := 0; tick < 3 && descent == nil; tick++ {
		result, err := h.World(eastOfBooth(30-float64(tick), 450)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil && result.Transmission.Category == contract.CategoryInstruction {
			descent = result.Transmission
		}
	}
	require.NotNil(t, descent)
	assert.Equal(t, "TEST123, descend and maintain one zero thousand.", descent.Text)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Empty(t, centerState(t, h).Assigned.Crossing)
}
