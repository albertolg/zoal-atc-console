package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// readbackWindow mirrors the package's own window.
const readbackWindow = 20 * time.Second

// heardAndUnanswered is an aircraft that has heard its taxi and not read it back.
func heardAndUnanswered(t *testing.T, next ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	h := complexGround(t, &speaking{turns: append([]judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
	}, next...)})
	h.World(at("gate12"))
	issued, err := h.Pilot(t.Context(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	word(t, h, issued.Transmission.ID, true)
	return h, issued.Transmission.ID
}

// overdue is the readback clock of a transmission running out after some time.
func overdue(t *testing.T, h *scenario.Harness, after time.Duration, id string) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(after).TimerID(t.Context(), id+":readback", "ground.readback_overdue")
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

// Ground said 67 of its 106 reminders in one simulated O'Hare flight, 25 December 2026,
// after the pilot had read back (G115).
func TestAReminderReachedAfterTheReadbackIsNotSaid(t *testing.T) {
	h, id := heardAndUnanswered(t, judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{
		"destination": "runway 07", "hold_short": "07",
	}})
	reminder := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, reminder)
	require.False(t, reminder.StaleAt.IsZero(), "one reached late is dropped")
	_, err := h.Pilot(t.Context(), "runway zero seven via Charlie, Alpha, hold short of runway zero seven, test one two three")
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.ReadBack)

	h.Advance(time.Minute)
	assert.Empty(t, word(t, h, reminder.ID, false).Timers, "nothing more is asked")
	assert.Nil(t, overdue(t, h, time.Second, id).Transmission)
}

func TestAReminderReachedLateIsSaidToAPilotWhoHasNotReadBack(t *testing.T) {
	h, id := heardAndUnanswered(t)
	first := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, first)

	for range 3 {
		waiting := overdue(t, h, 20*time.Second, id)
		assert.Nil(t, waiting.Transmission, "one in line at a time")
		require.Len(t, waiting.Timers, 1, "and it stays watched")

		inLine, decided := groundState(t, h).Reminding.ID, groundState(t, h).Reminding.At
		dropped := word(t, h, inLine, false)
		require.Len(t, dropped.Timers, 1)
		assert.Equal(t, decided.Add(20*time.Second), dropped.Timers[0].Deadline, "looked at again at once")
		assert.Zero(t, groundState(t, h).Taxi.Reminders, "one nobody heard does not count")
		assert.Empty(t, word(t, h, inLine, false).Timers, "twice is once")

		again := overdue(t, h, 0, id).Transmission
		require.NotNil(t, again)
		assert.Equal(t, first.Text, again.Text)
		assert.Equal(t, first.StaleAt.Add(-10*time.Second), again.OwedSince, "the first one's place in line")
	}

	word(t, h, groundState(t, h).Reminding.ID, true)
	second := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, second)
	assert.True(t, second.OwedSince.IsZero(), "a new one, in its own place")
	word(t, h, second.ID, true)
	last := overdue(t, h, readbackWindow, id)
	assert.Nil(t, last.Transmission)
	assert.Equal(t, "ground_readback_unacknowledged", last.NoActionReason, "two heard, and no more")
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
	assert.Equal(t, "ground_pilot_is_already_answering", result.NoActionReason)
}

// An aircraft waiting at the first of several runways is asked for its hold shorts
// without a limit. One of those dropped unsaid is still owed, though the two of the
// clock are spent.
func TestTheHoldShortsAreStillAskedForWhenTheirReminderIsDropped(t *testing.T) {
	h, taxi := sentThereAndBack(t)
	require.NoError(t, h.Played(t.Context()))
	atTheLine := standingAt(41.98479, -87.924082)
	h.World(atTheLine)
	for range 2 {
		require.NotNil(t, overdue(t, h, 30*time.Second, taxi.ID).Transmission)
		require.NoError(t, h.Played(t.Context()))
	}
	require.Equal(t, uint8(2), groundState(t, h).Taxi.Reminders)

	asked, err := h.Advance(3*time.Minute).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	quiet, err := h.Advance(3*time.Minute).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, quiet.Transmission, "one in line at a time")

	word(t, h, asked.Transmission.ID, false)
	again := overdue(t, h, 0, taxi.ID).Transmission
	require.NotNil(t, again)
	assert.Equal(t, asked.Transmission.Text, again.Text)
}

// At a simulated Denver UAL1079 had read back "hold position", and was told "verify taxi
// instructions, continue taxi to Gate B65" five times while it stood there.
func TestAnAircraftToldToHoldIsNotRemindedToTaxi(t *testing.T) {
	h := taxiing(t)
	taxi := groundState(t, h).Taxi
	require.False(t, taxi.ReadBack)
	heard(t, h, taxi.ID)
	hold := toldToHold(t, h)
	heard(t, h, hold)
	for range 3 {
		waiting := overdue(t, h, time.Minute, taxi.ID)
		assert.Nil(t, waiting.Transmission)
		require.Len(t, waiting.Timers, 1, "the clock runs on")
	}

	h.Advance(20 * time.Second)
	for range 10 {
		if going := reports(t, h, alone(t)).Transmission; going != nil {
			heard(t, h, going.ID)
			break
		}
	}
	require.Empty(t, groundState(t, h).SpacingHeld, "sent on")
	reminder := overdue(t, h, time.Minute, taxi.ID).Transmission
	require.NotNil(t, reminder, "and then asked")
	assert.Contains(t, reminder.Text, "verify taxi instructions")
}
