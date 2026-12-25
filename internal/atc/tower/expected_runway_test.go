package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A crossing handoff names a runway in the way of somewhere else. It must not
// be recorded as the runway the aircraft departs from, which is also passed on
// to Departure.

func TestACrossingHandoffIsNotADepartureRunway(t *testing.T) {
	h, _ := ottawa(t, &speaking{})

	accepted, err := h.Coordination(context.Background(), lentToCross("25", "07"))
	require.NoError(t, err)
	assert.Nil(t, accepted.Transmission, "coordination between controllers is not a transmission")

	state := towerState(t, h)
	assert.Empty(t, state.ExpectedRunway,
		"a runway in the way of somewhere else is not the runway this position departs them from")
	require.NotNil(t, state.Crossing, "and the crossing is recorded, which is what the runway was for")
	assert.Equal(t, "25", state.Crossing.Runway)
	assert.Equal(t, "07", state.Crossing.Destination)
}

// The departure handoff is the one that names the departure runway.
func TestADepartureHandoffIsStillTheRunwayItDepartsThemFrom(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "departure_request", Confidence: 0.95}}}
	h, _ := ottawa(t, model)

	_, err := h.Coordination(context.Background(), groundHandoff("25"))
	require.NoError(t, err)
	assert.Equal(t, "25", towerState(t, h).ExpectedRunway)
}

// Crossed over one runway, then handed over for departure from another: the
// second is the one it departs from.
func TestTheDepartureRunwayAfterACrossingIsTheOneGroundHandedOverFor(t *testing.T) {
	h, _ := ottawa(t, &speaking{})

	_, err := h.Coordination(context.Background(), lentToCross("25", "07"))
	require.NoError(t, err)
	require.Empty(t, towerState(t, h).ExpectedRunway)

	_, err = h.Coordination(context.Background(), groundHandoff("07"))
	require.NoError(t, err)
	assert.Equal(t, "07", towerState(t, h).ExpectedRunway,
		"the runway they were taxied to, not the one they were crossed over")
}

// Nor does a crossing overwrite a departure runway this position already holds.
func TestACrossingLeavesAnExpectedDepartureRunwayAlone(t *testing.T) {
	h, _ := ottawa(t, &speaking{})

	_, err := h.Coordination(context.Background(), groundHandoff("07"))
	require.NoError(t, err)
	_, err = h.Coordination(context.Background(), lentToCross("25", "07"))
	require.NoError(t, err)

	assert.Equal(t, "07", towerState(t, h).ExpectedRunway)
}
