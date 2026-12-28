package oceanic_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// marked is a level late to be heard, and the marker put in line behind it.
func marked(t *testing.T, h *scenario.Harness, id string) *contract.Transmission {
	t.Helper()
	marker := overdue(t, h, 90*time.Second, id).Transmission
	require.NotNil(t, marker, "something has to find out what became of the call")
	assert.True(t, marker.Stale(marker.StaleAt.Add(time.Millisecond)))
	assert.Empty(t, marker.Elements, "it is never said")
	return marker
}

// A call with no result may still be in line, however long that is.
func TestALevelStillInLineIsNotSaidAgain(t *testing.T) {
	h, id := awaitingReadback(t)
	assert.Nil(t, overdue(t, h, readbackWindow, id).Transmission)
	marker := marked(t, h, id)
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
			assert.Contains(t, again.Text, "climb and maintain flight level three seven zero")
			assert.NotEmpty(t, again.Elements, "the pilot may never have been told to climb")
			assert.Equal(t, 10*time.Second, again.StaleAt.Sub(marker.StaleAt.Add(after)))
			assert.False(t, oceanicState(t, h).Assigned.Heard, "not known to be heard until it is said")

			require.Len(t, word(t, h, again.ID, true).Timers, 1)
			assert.True(t, oceanicState(t, h).Assigned.Heard)
			word(t, h, id, false)
			assert.NotNil(t, oceanicState(t, h).Assigned, "a late result does not take back what was said again")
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
	assert.False(t, oceanicState(t, h).Assigned.Heard)
}

// The first call reported as not played, while the second is on its way.
func TestALevelSaidAgainIsNotWithdrawnForTheFirst(t *testing.T) {
	h, id := awaitingReadback(t)
	word(t, h, marked(t, h, id).ID, false)
	again := overdue(t, h, time.Minute, id).Transmission
	require.NotNil(t, again)
	word(t, h, id, false)
	require.NotNil(t, oceanicState(t, h).Assigned)
	word(t, h, again.ID, true)
	assert.True(t, oceanicState(t, h).Assigned.Heard)
}

// A pilot off the channel is told when they are back.
func TestALevelIsNotSaidAgainToAPilotOffTheChannel(t *testing.T) {
	h, id := awaitingReadback(t)
	word(t, h, marked(t, h, id).ID, false)
	h.Tune(gander + 25000)
	away := overdue(t, h, time.Minute, id)
	assert.Nil(t, away.Transmission)
	require.Len(t, away.Timers, 1)
	h.Tune(gander)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
}
