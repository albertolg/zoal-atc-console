package delivery_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// overdue is the readback clock of a clearance running out after some time.
func overdue(t *testing.T, h *scenario.Harness, after time.Duration, id string) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(after).TimerID(t.Context(), id+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	return result
}

// tooLate is word that a transmission was dropped because its turn came too late.
func tooLate(t *testing.T, h *scenario.Harness, id string) atcruntime.Result {
	t.Helper()
	result, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: id, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "a delivery result is never answered on the radio")
	return result
}

// All eight reminders Delivery said in one simulated O'Hare flight, 25 December 2026,
// came after the readback, at 22 seconds of the channel each (D68).
func TestAReminderReachedAfterTheReadbackIsNotSaid(t *testing.T) {
	h, clearance, model := readingBack(t)
	delivered(t, h, clearance.ID)
	reminder := overdue(t, h, readbackWindow, clearance.ID).Transmission
	require.NotNil(t, reminder)
	require.False(t, reminder.StaleAt.IsZero(), "one reached late is dropped")
	saysWith(t, h, model, readbackVerdict{}, map[string]string{"squawk": clearance.Squawk, "altitude_ft": "29000"})
	require.True(t, deliveryState(t, h).Clearance.ReadBack)

	h.Advance(time.Minute)
	assert.Empty(t, tooLate(t, h, reminder.ID).Timers, "nothing more is asked")
	assert.Nil(t, overdue(t, h, time.Second, clearance.ID).Transmission)
}

func TestAReminderReachedLateIsSaidToAPilotWhoHasNotReadBack(t *testing.T) {
	h, clearance, _ := readingBack(t)
	delivered(t, h, clearance.ID)
	first := overdue(t, h, readbackWindow, clearance.ID).Transmission
	require.NotNil(t, first)
	assert.True(t, first.OwedSince.IsZero())

	last := first
	for range 3 {
		h.Advance(20 * time.Second)
		require.Len(t, tooLate(t, h, last.ID).Timers, 1, "looked at again at once")
		assert.Zero(t, deliveryState(t, h).Clearance.Reminders, "one nobody heard does not count")
		assert.Empty(t, tooLate(t, h, last.ID).Timers, "twice is once")

		again := overdue(t, h, 0, clearance.ID).Transmission
		require.NotNil(t, again)
		assert.Equal(t, first.Text, again.Text)
		assert.Equal(t, first.StaleAt.Add(-10*time.Second), again.OwedSince, "the first one's place in line")
		last = again
	}

	delivered(t, h, last.ID)
	second := overdue(t, h, readbackWindow, clearance.ID).Transmission
	require.NotNil(t, second)
	assert.True(t, second.OwedSince.IsZero(), "a new one, in its own place")
	delivered(t, h, second.ID)
	done := overdue(t, h, readbackWindow, clearance.ID)
	assert.Nil(t, done.Transmission)
	assert.Equal(t, "delivery_readback_unacknowledged", done.NoActionReason, "two heard, and no more")
}

// The transcript of a readback made while the reminder waited may not be in yet.
func TestADroppedReminderWaitsForAPilotWhoIsAnswering(t *testing.T) {
	h, clearance, _ := readingBack(t)
	delivered(t, h, clearance.ID)
	reminder := overdue(t, h, readbackWindow, clearance.ID).Transmission
	require.NotNil(t, reminder)
	dropped := tooLate(t, h, reminder.ID)
	require.Len(t, dropped.Timers, 1)

	h.Captured(9)
	result, err := h.Fire(t.Context(), dropped.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_pilot_is_already_answering", result.NoActionReason)
}
