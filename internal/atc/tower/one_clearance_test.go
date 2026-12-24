package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Out of Incheon the first line-up-and-wait's readback timer fired 0.6
// seconds after the takeoff clearance that replaced it, and asked the pilot
// to verify the takeoff clearance they had barely heard (T34). A deadline for
// a clearance since replaced says nothing.
func TestAReadbackDeadlineForAReplacedClearanceSaysNothing(t *testing.T) {
	h, _, clearance := clearedForTakeoff(t)
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: clearance.ID, Delivered: true})
	require.NoError(t, err)

	stale, err := h.Fire(context.Background(), contract.TimerChange{
		ID: "an-earlier-line-up:tx:readback", Kind: "tower.readback_overdue",
	})
	require.NoError(t, err)
	assert.Nil(t, stale.Transmission)
	assert.Equal(t, "tower_readback_timer_superseded", stale.NoActionReason)

	due, err := h.Advance(readbackWindow).Fire(context.Background(), contract.TimerChange{
		ID: clearance.ID + ":readback", Kind: "tower.readback_overdue",
	})
	require.NoError(t, err)
	require.NotNil(t, due.Transmission, "its own deadline still reminds")
	assert.Contains(t, due.Transmission.Text, "verify readback")
}

// One clearance at a time. The takeoff clearance waits for the line-up to be
// read back: out of Incheon it was given with the reissued line-up still
// unanswered, the line-up readback then landed on it, and Tower said four
// things in twelve seconds (T34).
func TestTheTakeoffClearanceWaitsForTheLineUpReadback(t *testing.T) {
	h, runways := ottawa(t, readyThenReadsBack("25"))
	runways.givenTo("another-flight", "07/25", "departure")
	h.World(at("holdshort25", true))
	lined, err := h.Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.Contains(t, lined.Transmission.Text, "line up and wait")
	require.NoError(t, runways.Release(context.Background(), "CYOW", "07/25", "another-flight"))

	waiting, err := h.World(at("threshold25", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission, "not over a line-up still unanswered")
	assert.Equal(t, "tower_line_up_not_read_back", waiting.NoActionReason)

	readsBackLineUp(t, h)
	cleared, err := h.World(at("threshold25", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}
