package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival still far out is told to continue, and the landing clearance
// follows, unasked, once it is within landingClearanceMeters.
func TestNoLandingClearanceForAnArrivalStillFarOut(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "request": "full_stop"},
	}}}
	h, _ := ottawa(t, model)

	far := at("ninemileswest", false)
	result, err := h.World(far).Pilot(context.Background(), "ottawa tower test one two three inbound full stop runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, continue.", result.Transmission.Text)
	state := towerState(t, h)
	assert.Nil(t, state.Clearance, "no landing clearance nine miles out")
	assert.Empty(t, state.HoldsPavement, "no runway held for an aircraft nine miles out")
	require.NotNil(t, state.Continuing, "the clearance is owed")

	still, err := h.World(far).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission, "still far out: nothing yet")
	assert.Nil(t, towerState(t, h).Clearance)

	cleared, err := h.World(at("fivemile25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission, "close in with the runway free: cleared, unasked")
	assert.Contains(t, cleared.Transmission.Text, "runway two five")
	assert.Contains(t, cleared.Transmission.Text, "cleared to land")
}
