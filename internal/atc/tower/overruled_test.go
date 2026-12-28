package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A safety alert ends the older clearances still in line that it takes back
// (docs/development/routing-and-delivery.md, "Sending"). Tower is told each was never
// said.

func TestALandingClearanceOverruledByAGoAroundIsNotTheAircrafts(t *testing.T) {
	h, runways, clearance := clearedToLand(t, judgementStub{
		Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"},
	})
	runways.givenTo("JZA123", "07/25", "crossing")
	around := reportAfter(t, h.World(withTraffic(aloneOn25(0.7), "onrunway", "JZA123")), time.Second)
	require.NotNil(t, around.Transmission)
	require.Equal(t, contract.CategorySafetyAlert, around.Transmission.Category)
	require.Contains(t, around.Transmission.Text, "go around")

	dropped(t, h, clearance.ID)
	state := towerState(t, h)
	assert.Nil(t, state.Clearance)
	assert.True(t, state.GoAroundIssued)
	late, err := h.Advance(time.Minute).TimerID(t.Context(), clearance.ID+":readback", "tower.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, late.Transmission, "no readback of it is waited for")
	next := reportAfter(t, h.World(aloneOn25(0.3)), time.Second)
	if next.Transmission != nil {
		assert.NotContains(t, next.Transmission.Text, "cleared to land")
	}
}

// The clearance is not given again by itself: the runway is for the aircraft in
// distress, and the pilot calls when ready, as one who heard the clearance does.
func TestATakeoffClearanceOverruledByHoldPositionIsNotTheAircrafts(t *testing.T) {
	h, _, clearance := clearedForTakeoff(t)
	held, err := h.World(at("holdshort25", true)).Coordination(t.Context(), emergencyTraffic())
	require.NoError(t, err)
	require.Contains(t, held.Transmission.Text, "hold position")

	dropped(t, h, clearance.ID)
	assert.Nil(t, towerState(t, h).Clearance)
	late, err := h.Advance(time.Minute).TimerID(t.Context(), clearance.ID+":readback", "tower.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, late.Transmission)
}

func TestACrossingOverruledByHoldPositionIsNotTheAircrafts(t *testing.T) {
	h, runways, id := unheardAtTheLine(t)
	held, err := h.Coordination(t.Context(), emergencyTraffic())
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")

	dropped(t, h, id)
	runways.givenTo("mayday", "07/25", "arrival")
	for range 5 {
		assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission, "the runway is the other's")
	}
	require.NoError(t, runways.Release(t.Context(), "CYOW", "07/25", "mayday"))
	again := reportAfter(t, h, time.Second)
	require.NotNil(t, again.Transmission, "cleared once it is free, without asking")
	assert.Contains(t, again.Transmission.Text, "cross runway two five")
}
