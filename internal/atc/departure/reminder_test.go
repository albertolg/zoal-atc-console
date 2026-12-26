package departure_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const readbackOverdue = "departure.readback_overdue"

// climbing is an aircraft given eight thousand, and the transmission that said so.
func climbing(t *testing.T, next ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	h := identified(t, append([]judgementStub{climbToEight}, next...)...)
	_, err := h.Pilot(t.Context(), "request eight thousand")
	require.NoError(t, err)
	return h, departureState(t, h).Climb.ID
}

// overdue is the readback clock of a transmission running out after some time.
func overdue(t *testing.T, h *scenario.Harness, after time.Duration, id string) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(after).TimerID(t.Context(), id+":readback", readbackOverdue)
	require.NoError(t, err)
	return result
}

// word is the delivery result of a transmission: played, or dropped as out of date.
func word(t *testing.T, h *scenario.Harness, id string, played bool) atcruntime.Result {
	t.Helper()
	result := contract.DeliveryResult{TransmissionID: id, Delivered: played}
	if !played {
		result.Reason = contract.DeliveryStale
	}
	settled, err := h.Delivery(t.Context(), result)
	require.NoError(t, err)
	assert.Nil(t, settled.Transmission, "a delivery result is never answered on the radio")
	return settled
}

// marked is the climb late to be heard, and the marker put in line behind it.
func marked(t *testing.T, h *scenario.Harness, climb string) *contract.Transmission {
	t.Helper()
	marker := overdue(t, h, 90*time.Second, climb).Transmission
	require.NotNil(t, marker)
	assert.True(t, marker.Stale(marker.StaleAt.Add(time.Millisecond)))
	return marker
}

// Lindbergh 4538 out of O'Hare, 25 December 2026: its check-in was answered at minute
// 31.9 and said at 34.1, and "verify readback" was decided at 33.5 and 33.9 (P63).
func TestACallStillInLineIsNotRemindedAbout(t *testing.T) {
	h, climb := climbing(t)
	assert.Nil(t, overdue(t, h, readbackWindow, climb).Transmission)

	marked(t, h, climb)
	for range 12 {
		waiting := overdue(t, h, 30*time.Second, climb)
		assert.Nil(t, waiting.Transmission, "one marker, however long the line")
		require.Len(t, waiting.Timers, 1, "and it stays watched")
	}
	assert.Zero(t, departureState(t, h).Climb.Reminders)

	word(t, h, climb, true)
	assert.Empty(t, departureState(t, h).Reminding)
	reminder := overdue(t, h, readbackWindow, climb).Transmission
	require.NotNil(t, reminder, "heard and not read back, so now it is owed")
	assert.True(t, reminder.OwedSince.IsZero())
	assert.Equal(t, uint8(1), departureState(t, h).Climb.Reminders)
}

func TestACallThatIsReallyLostIsSaidAgain(t *testing.T) {
	h, climb := climbing(t)
	marker := marked(t, h, climb)

	reached := word(t, h, marker.ID, false)
	require.Len(t, reached.Timers, 1)
	assert.Greater(t, reached.Timers[0].Deadline.Sub(marker.StaleAt), readbackWindow, "the call may be playing now")

	again := overdue(t, h, 30*time.Second, climb).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "climb and maintain eight thousand")
	assert.Equal(t, marker.StaleAt, again.OwedSince, "from the marker's place in line")
	assert.Greater(t, again.StaleAt.Sub(again.OwedSince), 30*time.Second, "and this one may be said")

	word(t, h, again.ID, true)
	assert.True(t, departureState(t, h).Climb.Heard, "the reminder said the climb")
}

// With neither the call's result nor the marker's, it is still said again.
func TestACallNothingIsHeardOfIsSaidAgain(t *testing.T) {
	h, climb := climbing(t)
	marker := marked(t, h, climb)

	again := overdue(t, h, 10*time.Minute, climb).Transmission
	require.NotNil(t, again)
	assert.True(t, again.StaleAt.After(marker.StaleAt.Add(10*time.Minute)), "to be said")
}

func TestAReminderReachedAfterTheReadbackIsNotSaid(t *testing.T) {
	h, climb := climbing(t, readingBack)
	word(t, h, climb, true)
	reminder := overdue(t, h, readbackWindow, climb).Transmission
	require.NotNil(t, reminder)
	assert.False(t, reminder.StaleAt.IsZero(), "it does not wait in line past the readback")

	_, err := h.Pilot(t.Context(), "climb and maintain eight thousand")
	require.NoError(t, err)
	assert.Empty(t, word(t, h, reminder.ID, false).Timers)
	assert.Nil(t, overdue(t, h, time.Second, climb).Transmission)
}

func TestAReminderReachedLateIsSaidToAPilotWhoHasNotReadBack(t *testing.T) {
	h, climb := climbing(t)
	word(t, h, climb, true)
	first := overdue(t, h, readbackWindow, climb).Transmission
	require.NotNil(t, first)

	for range 4 {
		assert.Nil(t, overdue(t, h, 30*time.Second, climb).Transmission, "one reminder in line at a time")
		id := departureState(t, h).Reminding[0].ID
		dropped := word(t, h, id, false)
		require.Len(t, dropped.Timers, 1)
		assert.Zero(t, departureState(t, h).Climb.Reminders, "one nobody heard does not count")

		// Twice is once.
		assert.Empty(t, word(t, h, id, false).Timers)

		again := overdue(t, h, 0, climb).Transmission
		require.NotNil(t, again)
		assert.Equal(t, first.StaleAt.Add(-10*time.Second), again.OwedSince, "the first one's place in line")
	}
	word(t, h, departureState(t, h).Reminding[0].ID, true)

	second := overdue(t, h, readbackWindow, climb).Transmission
	require.NotNil(t, second)
	word(t, h, second.ID, true)
	last := overdue(t, h, readbackWindow, climb)
	assert.Nil(t, last.Transmission)
	assert.Equal(t, "departure_readback_unacknowledged", last.NoActionReason, "two heard, and no more")
}

// The transcript of a readback made while the reminder waited may not be in yet.
func TestADroppedReminderWaitsForAPilotWhoIsAnswering(t *testing.T) {
	h, climb := climbing(t)
	word(t, h, climb, true)
	reminder := overdue(t, h, readbackWindow, climb).Transmission
	require.NotNil(t, reminder)
	dropped := word(t, h, reminder.ID, false)
	assert.Equal(t, reminder.StaleAt.Add(-10*time.Second), dropped.Timers[0].Deadline, "looked at again at once")

	h.Captured(9)
	result, err := h.Fire(t.Context(), dropped.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_pilot_is_already_answering", result.NoActionReason)
}

// The call's own result, however late, is what counts: the pilot has the whole
// window from then, and a marker reached later says nothing about it.
func TestALateDeliveryResultOpensTheWindow(t *testing.T) {
	h, climb := climbing(t)
	marker := marked(t, h, climb)
	played := word(t, h, climb, true)
	require.Len(t, played.Timers, 1)

	assert.Empty(t, word(t, h, marker.ID, false).Timers, "the window is not cut short")
	assert.NotNil(t, overdue(t, h, readbackWindow, climb).Transmission)
}

// A climb replaced while the reminder about it waited is not asked about again.
func TestAReminderAboutAReplacedInstructionIsForgotten(t *testing.T) {
	h, climb := climbing(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "9000"},
	})
	word(t, h, climb, true)
	reminder := overdue(t, h, readbackWindow, climb).Transmission
	require.NotNil(t, reminder)
	_, err := h.Pilot(t.Context(), "request niner thousand")
	require.NoError(t, err)
	replaced := departureState(t, h).Climb.ID
	require.NotEqual(t, climb, replaced)

	assert.Empty(t, word(t, h, reminder.ID, false).Timers)
	word(t, h, replaced, true)
	next := overdue(t, h, readbackWindow, replaced).Transmission
	require.NotNil(t, next)
	assert.Contains(t, next.Text, "niner thousand")
	assert.True(t, next.OwedSince.IsZero(), "its own place, not the replaced one's")
	assert.Len(t, departureState(t, h).Reminding, 1)
}

// A vector has a clock and a line of its own, and is found lost the same way.
func TestAVectorThatIsReallyLostIsSaidAgain(t *testing.T) {
	h := vectoredOffTheSID(t)
	vector := departureState(t, h).Vector.ID
	marker := marked(t, h, vector)
	word(t, h, marker.ID, false)

	again := overdue(t, h, 30*time.Second, vector).Transmission
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "vectors to ILUSI")
}
