package center_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// heardAndUnanswered is an aircraft that has heard an instruction and not read it
// back, and the transmission that gave it.
func heardAndUnanswered(t *testing.T, next ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	h, id := awaitingReadback(t, next...)
	word(t, h, id, true)
	return h, id
}

func awaitingReadback(t *testing.T, next ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	h := identified(t, append([]judgementStub{
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"}},
	}, next...)...)
	_, err := h.Pilot(t.Context(), "request flight level three five zero")
	require.NoError(t, err)
	return h, centerState(t, h).Assigned.ID
}

// overdue is the readback clock of a transmission running out after some time.
func overdue(t *testing.T, h *scenario.Harness, after time.Duration, id string) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(after).TimerID(t.Context(), id+":readback", "center.readback_overdue")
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

// Center said 74 of its 115 reminders in one simulated O'Hare flight, 25 December 2026,
// after the pilot had read back (C109).
func TestAReminderReachedAfterTheReadbackIsNotSaid(t *testing.T) {
	h, id := heardAndUnanswered(t, judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}})
	reminder := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, reminder)
	require.False(t, reminder.StaleAt.IsZero(), "one reached late is dropped")
	assert.Contains(t, reminder.Text, "verify readback. ")
	assert.Contains(t, reminder.Text, "climb and maintain")
	_, err := h.Pilot(t.Context(), "climb and maintain flight level three five zero")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Assigned.ReadBack)

	h.Advance(time.Minute)
	assert.Empty(t, word(t, h, reminder.ID, false).Timers, "nothing more is asked")
	assert.Nil(t, overdue(t, h, time.Second, id).Transmission)
}

func TestAReminderReachedLateIsSaidToAPilotWhoHasNotReadBack(t *testing.T) {
	h, id := heardAndUnanswered(t)
	first := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, first)
	decided := first.StaleAt.Add(-10 * time.Second)
	assert.True(t, first.OwedSince.IsZero())

	for range 3 {
		waiting := overdue(t, h, 20*time.Second, id)
		assert.Nil(t, waiting.Transmission, "one in line at a time")
		require.Len(t, waiting.Timers, 1, "and it stays watched")

		inLine := centerState(t, h).Reminding[0].ID
		dropped := word(t, h, inLine, false)
		require.Len(t, dropped.Timers, 1)
		assert.Equal(t, decided.Add(20*time.Second), dropped.Timers[0].Deadline, "looked at again at once")
		assert.Zero(t, centerState(t, h).Assigned.Reminders, "one nobody heard does not count")
		assert.Empty(t, word(t, h, inLine, false).Timers, "twice is once")

		again := overdue(t, h, 0, id).Transmission
		require.NotNil(t, again)
		assert.Equal(t, first.Text, again.Text)
		assert.Equal(t, first.StaleAt.Add(-10*time.Second), again.OwedSince, "the first one's place in line")
		decided = again.StaleAt.Add(-10 * time.Second)
	}

	word(t, h, centerState(t, h).Reminding[0].ID, true)
	second := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, second)
	assert.True(t, second.OwedSince.IsZero(), "a new one, in its own place")
	word(t, h, second.ID, true)
	last := overdue(t, h, readbackWindow, id)
	assert.Nil(t, last.Transmission)
	assert.Equal(t, "center_readback_unacknowledged", last.NoActionReason, "two heard, and no more")
}

// On a free channel the reminders come when they always have: a window after the
// words, and a window after the first of them.
func TestRemindersOnAFreeChannelAreAWindowApart(t *testing.T) {
	h, id := awaitingReadback(t)
	played := word(t, h, id, true)
	for range 2 {
		require.Len(t, played.Timers, 1)
		reminder := overdue(t, h, readbackWindow, id)
		require.NotNil(t, reminder.Transmission)
		assert.Equal(t, played.Timers[0].Deadline, reminder.Transmission.StaleAt.Add(-10*time.Second))

		h.Advance(5 * time.Second)
		heard := word(t, h, reminder.Transmission.ID, true)
		require.Len(t, heard.Timers, 1)
		assert.Equal(t, played.Timers[0].Deadline.Add(5*time.Second+readbackWindow), heard.Timers[0].Deadline)
		assert.Empty(t, centerState(t, h).Reminding)
		played = heard
	}
}

// The transcript of a readback made while the reminder waited may not be in yet.
func TestADroppedReminderWaitsForAPilotWhoIsAnswering(t *testing.T) {
	h, id := heardAndUnanswered(t)
	reminder := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, reminder)
	dropped := word(t, h, reminder.ID, false)
	require.Len(t, dropped.Timers, 1)

	h.Captured(9)
	result, err := h.Fire(t.Context(), dropped.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_pilot_is_already_answering", result.NoActionReason)
}

// A reminder no word ever comes of does not stop the next.
func TestAReminderNothingIsHeardOfIsDecidedAgain(t *testing.T) {
	h, id := heardAndUnanswered(t)
	require.NotNil(t, overdue(t, h, readbackWindow, id).Transmission)
	assert.Nil(t, overdue(t, h, 3*time.Minute, id).Transmission)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
}

// An arrival is asked for once. Dropped unsaid, it is still owed.
func TestAnArrivalIsAskedForOnceHoweverLongTheLine(t *testing.T) {
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	_, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, centerState(t, h).ArrivalClearance)
	id := centerState(t, h).ArrivalClearance.ID
	word(t, h, id, true)

	first := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, first)
	require.Len(t, word(t, h, first.ID, false).Timers, 1)
	again := overdue(t, h, 0, id).Transmission
	require.NotNil(t, again)
	assert.Equal(t, first.Text, again.Text)
	assert.Empty(t, word(t, h, again.ID, true).Timers)
}
