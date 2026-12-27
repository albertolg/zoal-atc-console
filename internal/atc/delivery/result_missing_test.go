package delivery_test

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
	marker := overdue(t, h, 90*time.Second, id).Transmission
	require.NotNil(t, marker, "something has to find out what became of the call")
	assert.True(t, marker.Stale(marker.StaleAt.Add(time.Millisecond)))
	assert.Empty(t, marker.Elements, "it is never said")
	return marker
}

// A call with no result may still be in line, however long that is.
func TestAClearanceStillInLineIsNotSaidAgain(t *testing.T) {
	h, clearance, _ := readingBack(t)
	assert.Nil(t, overdue(t, h, readbackWindow, clearance.ID).Transmission)
	marker := marked(t, h, clearance.ID)
	for range 9 {
		waiting := overdue(t, h, time.Minute, clearance.ID)
		assert.Nil(t, waiting.Transmission)
		require.Len(t, waiting.Timers, 1, "and it stays watched")
	}
	delivered(t, h, clearance.ID)
	assert.Empty(t, tooLate(t, h, marker.ID).Timers, "the window is not cut short")
	reminder := overdue(t, h, readbackWindow, clearance.ID).Transmission
	require.NotNil(t, reminder)
	assert.True(t, reminder.OwedSince.IsZero())
	assert.Empty(t, reminder.Elements, "heard already")
}

func TestAClearanceNothingIsHeardOfIsSaidAgain(t *testing.T) {
	for name, wordOfMarker := range map[string]bool{"the line has reached it": true, "no word of the marker either": false} {
		t.Run(name, func(t *testing.T) {
			h, clearance, _ := readingBack(t)
			marker := marked(t, h, clearance.ID)
			after := 10 * time.Minute
			if wordOfMarker {
				reached := tooLate(t, h, marker.ID)
				require.Len(t, reached.Timers, 1)
				assert.Greater(t, reached.Timers[0].Deadline.Sub(marker.StaleAt), readbackWindow, "the call may be playing now")
				after = time.Minute
			}
			again := overdue(t, h, after, clearance.ID).Transmission
			require.NotNil(t, again)
			assert.Contains(t, again.Text, "verify clearance readback. ")
			assert.NotEmpty(t, again.Elements, "the pilot may never have been cleared")
			assert.False(t, deliveryState(t, h).Clearance.Heard, "not known to be heard until it is said")

			delivered(t, h, again.ID)
			assert.True(t, deliveryState(t, h).Clearance.Heard)
			failing(t, h, clearance.ID)
			assert.NotNil(t, deliveryState(t, h).Clearance, "a late result does not take back what was said again")
		})
	}
}

// Two that nothing is heard of either, and no more.
func TestAClearanceIsSaidAgainOnlyTwice(t *testing.T) {
	h, clearance, _ := readingBack(t)
	tooLate(t, h, marked(t, h, clearance.ID).ID)
	assert.NotNil(t, overdue(t, h, time.Minute, clearance.ID).Transmission)
	assert.Nil(t, overdue(t, h, time.Minute, clearance.ID).Transmission, "one in line at a time")
	assert.NotNil(t, overdue(t, h, 4*time.Minute, clearance.ID).Transmission)
	last := overdue(t, h, 4*time.Minute, clearance.ID)
	assert.Nil(t, last.Transmission)
	assert.Empty(t, last.Timers)
	assert.False(t, deliveryState(t, h).Clearance.Heard)
}

// A cockpit that cannot play it is not told without end.
func TestAClearanceThatCannotBePlayedIsSaidAgainOnlyTwice(t *testing.T) {
	h, clearance, _ := readingBack(t)
	tooLate(t, h, marked(t, h, clearance.ID).ID)
	said := 0
	for range 20 {
		if again := overdue(t, h, 2*time.Minute, clearance.ID).Transmission; again != nil {
			failing(t, h, again.ID)
			said++
		}
	}
	assert.Equal(t, 2, said)
}

// The first call reported as not played, while the second is on its way.
func TestAClearanceSaidAgainIsNotWithdrawnForTheFirst(t *testing.T) {
	h, clearance, _ := readingBack(t)
	tooLate(t, h, marked(t, h, clearance.ID).ID)
	again := overdue(t, h, time.Minute, clearance.ID).Transmission
	require.NotNil(t, again)
	failing(t, h, clearance.ID)
	require.NotNil(t, deliveryState(t, h).Clearance)
	delivered(t, h, again.ID)
	assert.True(t, deliveryState(t, h).Clearance.Heard)
}

func TestAClearanceIsNotSaidAgainOnceItNoLongerHolds(t *testing.T) {
	h, clearance, _ := readingBack(t)
	marker := marked(t, h, clearance.ID)
	tooLate(t, h, marker.ID)
	h.World(contract.WorldView{ObservedAt: marker.StaleAt.Add(time.Minute), Ownship: contract.AircraftState{
		LatitudeDeg: 45.32, LongitudeDeg: -75.67, AltitudeFtMSL: 3000, GroundspeedKts: 200,
	}})
	assert.Nil(t, overdue(t, h, time.Minute, clearance.ID).Transmission, "airborne")
}

// A pilot off the channel is told when they are back.
func TestAClearanceIsNotSaidAgainToAPilotOffTheChannel(t *testing.T) {
	h, clearance, _ := readingBack(t)
	tooLate(t, h, marked(t, h, clearance.ID).ID)
	h.Tune(121900000)
	away := overdue(t, h, time.Minute, clearance.ID)
	assert.Nil(t, away.Transmission)
	require.Len(t, away.Timers, 1)
}
