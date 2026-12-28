package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// issued is an aircraft at its gate given a taxi it may not have heard.
func issued(t *testing.T) (*scenario.Harness, string) {
	t.Helper()
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
	}})
	h.World(at("gate12"))
	said, err := h.Pilot(t.Context(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	return h, said.Transmission.ID
}

// marked is a taxi late to be heard, and the marker put in line behind it.
func marked(t *testing.T, h *scenario.Harness, id string) *contract.Transmission {
	t.Helper()
	marker := overdue(t, h, 90*time.Second, id).Transmission
	require.NotNil(t, marker, "something has to find out what became of the call")
	assert.True(t, marker.Stale(marker.StaleAt.Add(time.Millisecond)))
	assert.Empty(t, marker.Elements, "it is never said")
	return marker
}

// A call with no result may still be in line, however long that is.
func TestATaxiStillInLineIsNotSaidAgain(t *testing.T) {
	h, id := issued(t)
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

// UAL1061 waited 25 minutes at its gate at O'Hare, 25 December 2026.
func TestATaxiNothingIsHeardOfIsSaidAgain(t *testing.T) {
	for name, wordOfMarker := range map[string]bool{"the line has reached it": true, "no word of the marker either": false} {
		t.Run(name, func(t *testing.T) {
			h, id := issued(t)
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
			assert.Contains(t, again.Text, "hold short of runway zero seven")
			require.Len(t, again.Elements, 1, "the pilot may never have been told to taxi")
			assert.Equal(t, []string{"07"}, again.Elements[0].HoldShort)
			assert.Equal(t, marker.StaleAt, again.OwedSince, "in the marker's place in line")
			assert.False(t, groundState(t, h).Taxi.Heard, "not known to be heard until it is said")

			require.Len(t, word(t, h, again.ID, true).Timers, 1)
			assert.True(t, groundState(t, h).Taxi.Heard)
			word(t, h, id, false)
			assert.NotNil(t, groundState(t, h).Taxi, "a late result does not take back what was said again")
		})
	}
}

// Two that nothing is heard of either, and no more.
func TestATaxiIsSaidAgainOnlyTwice(t *testing.T) {
	h, id := issued(t)
	word(t, h, marked(t, h, id).ID, false)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
	assert.NotNil(t, overdue(t, h, 4*time.Minute, id).Transmission)
	last := overdue(t, h, 4*time.Minute, id)
	assert.Nil(t, last.Transmission)
	assert.Empty(t, last.Timers)
	assert.False(t, groundState(t, h).Taxi.Heard)
}

// The first call reported as not played, while the second is on its way.
func TestATaxiSaidAgainIsNotWithdrawnForTheFirst(t *testing.T) {
	h, id := issued(t)
	word(t, h, marked(t, h, id).ID, false)
	again := overdue(t, h, time.Minute, id).Transmission
	require.NotNil(t, again)
	word(t, h, id, false)
	require.NotNil(t, groundState(t, h).Taxi)
	word(t, h, again.ID, true)
	assert.True(t, groundState(t, h).Taxi.Heard)
}

// A route joined from beyond a hold line has lost its hold short, so an aircraft
// already at the line hears the words and is given no route to fly.
func TestAnAircraftAtItsHoldLineIsNotGivenTheRouteAgain(t *testing.T) {
	h, id := issued(t)
	word(t, h, marked(t, h, id).ID, false)
	h.World(at("hold07"))
	again := overdue(t, h, time.Minute, id).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "hold short of runway zero seven")
	assert.Empty(t, again.Elements)
}

// A pilot off the channel is told when they are back.
func TestATaxiIsNotSaidAgainToAPilotOffTheChannel(t *testing.T) {
	h, id := issued(t)
	word(t, h, marked(t, h, id).ID, false)
	h.Tune(groundChannel + 25000)
	away := overdue(t, h, time.Minute, id)
	assert.Nil(t, away.Transmission)
	require.Len(t, away.Timers, 1)
	h.Tune(groundChannel)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
}
