package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Chengdu AC21 was cleared to land nine miles out with 3U8768 on a
// two-mile final to the same runway, and was sent around when it was still
// rolling out (T35). Number two behind an arrival in the air continues, and
// is cleared once the runway is free (ICAO Doc 4444 7.10).
func TestNoLandingClearanceBehindAnArrivalStillOnFinal(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"},
	}}}
	h, _ := ottawa(t, model)
	behind := flying(at("fivemile25", false), "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25"))

	result, err := h.World(behind).Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, continue, traffic one mile final.", result.Transmission.Text)
	state := towerState(t, h)
	assert.Nil(t, state.Clearance, "no landing clearance with an arrival ahead")
	require.NotNil(t, state.Continuing, "the clearance is owed")

	still, err := h.World(behind).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)

	cleared, err := h.World(at("fivemile25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission, "the runway is free: cleared, unasked")
	assert.Contains(t, cleared.Transmission.Text, "cleared to land")
}
