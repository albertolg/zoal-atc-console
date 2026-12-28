package center_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// marked is a call late to be heard, and the marker put in line behind it.
func marked(t *testing.T, h *scenario.Harness, id string) *contract.Transmission {
	t.Helper()
	marker := overdue(t, h, 90*time.Second, id).Transmission
	require.NotNil(t, marker, "something has to find out what became of the call")
	assert.True(t, marker.Stale(marker.StaleAt.Add(time.Millisecond)))
	assert.Empty(t, marker.Elements, "it is never said")
	return marker
}

// sentDirect is an aircraft at 74°W sent direct to EASTB, which it may not have
// heard.
func sentDirect(t *testing.T) (*scenario.Harness, string) {
	t.Helper()
	h := directing(t, judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": "eastb"}})
	_, err := h.Pilot(t.Context(), "request direct EASTB")
	require.NoError(t, err)
	require.NotNil(t, centerState(t, h).DirectClearance)
	return h, centerState(t, h).DirectClearance.ID
}

// A call with no result may still be in line, however long that is.
func TestALevelStillInLineIsNotSaidAgain(t *testing.T) {
	h, id := awaitingReadback(t)
	said := centerState(t, h).LastSaid
	marker := marked(t, h, id)
	assert.Equal(t, said, centerState(t, h).LastSaid, "nothing new was said")
	for range 9 {
		waiting := overdue(t, h, time.Minute, id)
		assert.Nil(t, waiting.Transmission)
		require.Len(t, waiting.Timers, 1, "and it stays watched")
	}
	require.Len(t, word(t, h, id, true).Timers, 1)
	assert.Empty(t, word(t, h, marker.ID, false).Timers, "the window is not cut short")
	reminder := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, reminder)
	assert.True(t, reminder.OwedSince.IsZero())
	assert.Empty(t, reminder.Elements, "heard already")
}

// AAL1670's climb waited 58 minutes at O'Hare, 25 December 2026.
func TestALevelNothingIsHeardOfIsSaidAgain(t *testing.T) {
	for name, wordOfMarker := range map[string]bool{"the line has reached it": true, "no word of the marker either": false} {
		t.Run(name, func(t *testing.T) {
			h, id := awaitingReadback(t)
			marker := marked(t, h, id)
			after := 10 * time.Minute
			if wordOfMarker {
				reached := word(t, h, marker.ID, false)
				require.Len(t, reached.Timers, 1)
				assert.Greater(t, reached.Timers[0].Deadline.Sub(marker.StaleAt), readbackWindow, "the call may be playing now")
				after = time.Minute
			}
			again := overdue(t, h, after, id).Transmission
			require.NotNil(t, again)
			assert.Contains(t, again.Text, "climb and maintain")
			assert.NotEmpty(t, again.Elements, "the pilot may never have been told to climb")
			assert.False(t, centerState(t, h).Assigned.Heard, "not known to be heard until it is said")

			require.Len(t, word(t, h, again.ID, true).Timers, 1)
			assert.True(t, centerState(t, h).Assigned.Heard)
			word(t, h, id, false)
			assert.NotNil(t, centerState(t, h).Assigned, "a late result does not take back what was said again")
		})
	}
}

// Two that nothing is heard of either, and no more.
func TestALevelIsSaidAgainOnlyTwice(t *testing.T) {
	h, id := awaitingReadback(t)
	word(t, h, marked(t, h, id).ID, false)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
	assert.NotNil(t, overdue(t, h, 4*time.Minute, id).Transmission)
	last := overdue(t, h, 4*time.Minute, id)
	assert.Nil(t, last.Transmission)
	assert.Empty(t, last.Timers)
	assert.False(t, centerState(t, h).Assigned.Heard)
}

// The first call reported as not played, while the second is on its way.
func TestALevelSaidAgainIsNotWithdrawnForTheFirst(t *testing.T) {
	h, id := awaitingReadback(t)
	word(t, h, marked(t, h, id).ID, false)
	again := overdue(t, h, time.Minute, id).Transmission
	require.NotNil(t, again)
	word(t, h, id, false)
	require.NotNil(t, centerState(t, h).Assigned)
	word(t, h, again.ID, true)
	assert.True(t, centerState(t, h).Assigned.Heard)
}

// A level that was separated when it was given is not given again into traffic.
func TestALevelIsNotSaidAgainIntoTraffic(t *testing.T) {
	h, id := awaitingReadback(t)
	word(t, h, marked(t, h, id).ID, false)
	h.World(participant(flying(-74, 23000, 90), "ac21", 90, 4, 35000, 90, 440))
	held := overdue(t, h, time.Minute, id)
	assert.Nil(t, held.Transmission)
	require.Len(t, held.Timers, 1)
	h.World(flying(-74, 23000, 90))
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
}

func TestADirectNothingIsHeardOfIsSaidAgain(t *testing.T) {
	h, id := sentDirect(t)
	word(t, h, marked(t, h, id).ID, false)
	again := overdue(t, h, time.Minute, id).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "proceed direct EASTB")
	require.Len(t, again.Elements, 1)
	assert.Equal(t, "EASTB", again.Elements[0].Fix)
	word(t, h, id, false)
	require.Equal(t, "EASTB", centerState(t, h).Direct, "the second one is on its way")

	require.Len(t, word(t, h, again.ID, true).Timers, 1)
	assert.True(t, centerState(t, h).DirectClearance.Heard)
	require.NotNil(t, overdue(t, h, readbackWindow, id).Transmission, "asked for once after it was heard")
}

func TestADirectIsSaidAgainOnlyTwice(t *testing.T) {
	h, id := sentDirect(t)
	word(t, h, marked(t, h, id).ID, false)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
	assert.NotNil(t, overdue(t, h, 4*time.Minute, id).Transmission)
	last := overdue(t, h, 4*time.Minute, id)
	assert.Nil(t, last.Transmission)
	assert.Empty(t, last.Timers)
}

// Sent back to it, the aircraft would turn around.
func TestADirectToAFixPassedIsNotSaidAgain(t *testing.T) {
	h, id := sentDirect(t)
	word(t, h, marked(t, h, id).ID, false)
	h.World(flying(-71.5, 35000, 90))
	last := overdue(t, h, time.Minute, id)
	assert.Nil(t, last.Transmission)
	assert.Empty(t, last.Timers)
}

func TestAnArrivalNothingIsHeardOfIsSaidAgain(t *testing.T) {
	h := intoVancouver(t, "08R", eastOfBooth(66, 440))
	due := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, due)
	id := centerState(t, h).ArrivalClearance.ID
	word(t, h, marked(t, h, id).ID, false)
	again := overdue(t, h, time.Minute, id).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "descend via the CANUC seven arrival, landing east.")
	assert.Equal(t, contract.CategoryClearance, again.Category)
	assert.Equal(t, due.Elements, again.Elements)
	word(t, h, again.ID, true)
	assert.True(t, centerState(t, h).ArrivalClearance.Heard)
}
