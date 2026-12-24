package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Follow the greens (#1041): the taxi route Ground cleared, lit in the cockpit
// from the moment it is read back, to the hold short and no further.

// readBackTaxi is a taxi to the runway given by button and read back.
func readBackTaxi(t *testing.T, runway string) *scenario.Harness {
	t.Helper()
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, runway)
	h.World(at("gate12"))
	_, err := h.Press(ctx, "taxi_departure")
	require.NoError(t, err)

	guidance, guided, err := h.Guidance(ctx)
	require.NoError(t, err)
	require.True(t, guided, "Ground is a role that lights its routes")
	assert.True(t, guidance.IsZero(), "nothing is lit before the pilot has read it back")

	require.NoError(t, h.Played(ctx))
	guidance, _, err = h.Guidance(ctx)
	require.NoError(t, err)
	assert.True(t, guidance.IsZero(), "heard is not read back")

	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	_, err = h.Press(ctx, key)
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.ReadBack)
	return h
}

func TestAReadBackTaxiIsLitToItsHoldShort(t *testing.T) {
	ctx := context.Background()
	h := readBackTaxi(t, "14")
	taxi := groundState(t, h).Taxi

	guidance, _, err := h.Guidance(ctx)
	require.NoError(t, err)
	require.False(t, guidance.IsZero(), "read back, the route is lit")
	require.NoError(t, guidance.Validate())
	assert.Equal(t, taxi.ID, guidance.ID)
	assert.Equal(t, taxi.Route, guidance.Taxiways)
	assert.True(t, guidance.DestinationRunway)

	require.GreaterOrEqual(t, len(guidance.Points), 2)
	assert.Equal(t, taxi.Path[0], guidance.Points[0].Node, "from where the taxi was given")
	last := guidance.Points[len(guidance.Points)-1]
	assert.Equal(t, "14", last.HoldShort, "ending on a stop bar before the runway")
	for _, point := range guidance.Points[:len(guidance.Points)-1] {
		assert.Empty(t, point.HoldShort, "one stop bar, where the aircraft stops")
	}
}

// Handed to Tower at the hold, the route is Tower's to continue in words, and
// Ground's lights go out.
func TestTheLightsGoOutWhenTowerHasTheAircraft(t *testing.T) {
	ctx := context.Background()
	h := readBackTaxi(t, "14")

	h.World(at("hold14"))
	_, err := h.Press(ctx, "holding_short")
	require.NoError(t, err)
	guidance, _, err := h.Guidance(ctx)
	require.NoError(t, err)
	assert.False(t, guidance.IsZero(), "offered to Tower is still Ground's, stop bar lit")

	_, err = h.Coordination(ctx, *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	guidance, _, err = h.Guidance(ctx)
	require.NoError(t, err)
	assert.True(t, guidance.IsZero())
}

// A route that crosses a runway on the way is lit only to that runway: the
// crossing is Tower's, and the rest of the taxi is lit when it is said again
// and read back.
func TestARouteCrossingARunwayIsLitOnlyToIt(t *testing.T) {
	ctx := context.Background()
	h := readBackTaxi(t, "25")
	taxi := groundState(t, h).Taxi
	require.NotEmpty(t, taxi.HoldShort, "the fixture's route to 25 has to cross a runway")
	guidance, _, err := h.Guidance(ctx)
	require.NoError(t, err)
	require.False(t, guidance.IsZero())
	last := guidance.Points[len(guidance.Points)-1]
	assert.Equal(t, taxi.HoldShort, last.HoldShort)
	assert.Less(t, len(guidance.Points), len(taxi.Path), "the route beyond the crossing is not lit")
}
