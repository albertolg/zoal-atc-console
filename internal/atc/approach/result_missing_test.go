package approach_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// marked is a clearance late to be heard, and the marker put in line behind it.
func marked(t *testing.T, h *scenario.Harness, id string) *contract.Transmission {
	t.Helper()
	marker := overdue(t, h, 65*time.Second, id).Transmission
	require.NotNil(t, marker, "something has to find out what became of the clearance")
	assert.True(t, marker.Stale(marker.StaleAt.Add(time.Millisecond)))
	assert.Empty(t, marker.Elements, "it is never said")
	return marker
}

// passed is the line getting past a clearance nobody has said a word about, and the
// clearance taken back for it.
func passed(t *testing.T, h *scenario.Harness, id string) {
	t.Helper()
	require.Len(t, word(t, h, marked(t, h, id).ID, false).Timers, 1)
	assert.Equal(t, "approach_clearance_never_heard", overdue(t, h, 30*time.Second, id).NoActionReason)
}

// #1640: 145 log entries in one simulated O'Hare flight were clearances taken back at a
// minute, some of them with the first still in line, and given again behind it.
func TestAClearanceStillInLineIsNotTakenBack(t *testing.T) {
	h, id := awaitingReadback(t)
	marker := marked(t, h, id)
	for range 9 {
		waiting := overdue(t, h, time.Minute, id)
		assert.Equal(t, "approach_clearance_may_be_in_line", waiting.NoActionReason)
		assert.Nil(t, waiting.Transmission, "one marker is enough")
		require.Len(t, waiting.Timers, 1, "and it stays watched")
		require.NotNil(t, approachState(t, h).Approach)
	}
	heard := word(t, h, id, true)
	require.Len(t, heard.Timers, 1)
	assert.Empty(t, word(t, h, marker.ID, false).Timers, "the window is not cut short")
	reminder := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, reminder, "and the marker does not stand in for a reminder")
	assert.True(t, reminder.OwedSince.IsZero())
}

func TestAMarkerReachedGivesTheClearanceTimeToPlay(t *testing.T) {
	h, id := awaitingReadback(t)
	marker := marked(t, h, id)
	reached := word(t, h, marker.ID, false)
	require.Len(t, reached.Timers, 1)
	assert.Greater(t, reached.Timers[0].Deadline.Sub(marker.StaleAt), readbackWindow, "it may be playing now")
	require.NotNil(t, approachState(t, h).Approach)

	word(t, h, id, true)
	assert.True(t, approachState(t, h).Approach.Heard)
	assert.NotNil(t, overdue(t, h, readbackWindow, id).Transmission, "reminded as any other")
}

func TestAClearanceIsTakenBackWithNoWordOfItsMarkerEither(t *testing.T) {
	h, id := awaitingReadback(t)
	marked(t, h, id)
	assert.Equal(t, "approach_clearance_may_be_in_line", overdue(t, h, 9*time.Minute, id).NoActionReason)
	assert.Equal(t, "approach_clearance_never_heard", overdue(t, h, 2*time.Minute, id).NoActionReason)
	assert.Nil(t, approachState(t, h).Approach)
}

// The result may be what was lost, and the readback on its way.
func TestAClearanceIsNotTakenBackFromAPilotWhoIsAnswering(t *testing.T) {
	h, id := awaitingReadback(t)
	reached := word(t, h, marked(t, h, id).ID, false)
	require.Len(t, reached.Timers, 1)
	h.Captured(9)
	result, err := h.Fire(t.Context(), reached.Timers[0])
	require.NoError(t, err)
	assert.Equal(t, "approach_pilot_is_already_answering", result.NoActionReason)
	assert.NotNil(t, approachState(t, h).Approach)
}
