package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A crossing handoff names a runway in the way of somewhere else, and this
// position used to write it down as the runway it would launch the aircraft
// from.
//
// From the cockpit at CYYZ. Ground offered a crossing of 15L with the taxi
// going to 05; this recorded ExpectedRunway "15L" before it read the purpose,
// and there it stayed. The pilot later called for departure, was worked on the
// runway they had just been crossed over, and Departure took its own
// departureRunway from the handoff that followed — so it chose the 15 runway
// transition of a SID the aircraft flew off 05. One field, three positions
// wrong, from one field being filled in a line too early.
//
// Nothing needs it during a crossing: saidRunway prefers Crossing.Runway, which
// is the end Ground asked about and is expecting back.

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

// The departure handoff is the one that names it, and still does.
func TestADepartureHandoffIsStillTheRunwayItDepartsThemFrom(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "departure_request", Confidence: 0.95}}}
	h, _ := ottawa(t, model)

	_, err := h.Coordination(context.Background(), groundHandoff("25"))
	require.NoError(t, err)
	assert.Equal(t, "25", towerState(t, h).ExpectedRunway)
}

// And the whole sequence the live flight flew: crossed over one runway, then
// handed over for departure from another. The second is what this position
// launches them from.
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

// A crossing does not overwrite a departure runway this position already holds
// either, which is the same rule from the other direction.
func TestACrossingLeavesAnExpectedDepartureRunwayAlone(t *testing.T) {
	h, _ := ottawa(t, &speaking{})

	_, err := h.Coordination(context.Background(), groundHandoff("07"))
	require.NoError(t, err)
	_, err = h.Coordination(context.Background(), lentToCross("25", "07"))
	require.NoError(t, err)

	assert.Equal(t, "07", towerState(t, h).ExpectedRunway)
}
