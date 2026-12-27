package tower_test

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
	h, _, clearance := clearedForTakeoff(t, next...)
	return h, clearance.ID
}

// overdue is the readback clock of a transmission running out after some time.
func overdue(t *testing.T, h *scenario.Harness, after time.Duration, id string) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(after).TimerID(t.Context(), id+":readback", "tower.readback_overdue")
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

// AAL1424 out of O'Hare, simulated 25 December 2026: reminded at minute 65.6, read back
// six seconds later, and told "verify readback" 52 seconds after that (T84).
func TestAReminderReachedAfterTheReadbackIsNotSaid(t *testing.T) {
	h, id := heardAndUnanswered(t, judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}})
	reminder := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, reminder)
	assert.Equal(t, towerState(t, h).Reminding.At.Add(10*time.Second), reminder.StaleAt, "one reached late is dropped")
	assert.Contains(t, reminder.Text, "verify readback. ")
	assert.Contains(t, reminder.Text, "cleared for takeoff")
	_, err := h.Pilot(t.Context(), "runway two five cleared for takeoff")
	require.NoError(t, err)
	require.True(t, towerState(t, h).Clearance.ReadBack)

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

		inLine := towerState(t, h).Reminding.ID
		dropped := word(t, h, inLine, false)
		require.Len(t, dropped.Timers, 1)
		assert.Equal(t, decided.Add(20*time.Second), dropped.Timers[0].Deadline, "looked at again at once")
		assert.Zero(t, towerState(t, h).Clearance.Reminders, "one nobody heard does not count")
		assert.Empty(t, word(t, h, inLine, false).Timers, "twice is once")

		again := overdue(t, h, 0, id).Transmission
		require.NotNil(t, again)
		assert.Equal(t, first.Text, again.Text)
		assert.Equal(t, first.StaleAt.Add(-10*time.Second), again.OwedSince, "the first one's place in line")
		decided = again.StaleAt.Add(-10 * time.Second)
	}

	word(t, h, towerState(t, h).Reminding.ID, true)
	second := overdue(t, h, readbackWindow, id).Transmission
	require.NotNil(t, second)
	assert.True(t, second.OwedSince.IsZero(), "a new one, in its own place")
	word(t, h, second.ID, true)
	last := overdue(t, h, readbackWindow, id)
	assert.Nil(t, last.Transmission)
	assert.Equal(t, "tower_readback_unacknowledged", last.NoActionReason, "two heard, and no more")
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
		assert.Nil(t, towerState(t, h).Reminding)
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
	assert.Equal(t, "tower_pilot_is_already_answering", result.NoActionReason)
}

// A reminder no word ever comes of does not stop the next.
func TestAReminderNothingIsHeardOfIsDecidedAgain(t *testing.T) {
	h, id := heardAndUnanswered(t)
	require.NotNil(t, overdue(t, h, readbackWindow, id).Transmission)
	assert.Nil(t, overdue(t, h, 3*time.Minute, id).Transmission)
	assert.NotNil(t, overdue(t, h, time.Minute, id).Transmission)
}

// A pilot who never reads a line-up back is cleared for takeoff when they always
// were, however long the reminders wait for the channel.
func TestALineUpNeverReadBackDoesNotHoldTheRunwayForTheChannel(t *testing.T) {
	h, runways := ottawa(t, readyThenReadsBack("25"))
	runways.givenTo("another-flight", "07/25", "departure")
	h.World(at("holdshort25", true))
	lined, err := h.Pilot(t.Context(), "ready for departure runway two five")
	require.NoError(t, err)
	require.Contains(t, lined.Transmission.Text, "line up and wait")
	require.NoError(t, runways.Release(t.Context(), "CYOW", "07/25", "another-flight"))
	id := towerState(t, h).Clearance.ID
	word(t, h, id, true)
	report := func() atcruntime.Result {
		result, err := h.World(at("threshold25", true)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return result
	}

	first := overdue(t, h, readbackWindow, id)
	require.NotNil(t, first.Transmission)
	require.Len(t, first.Timers, 1)
	assert.Nil(t, report().Transmission, "not over a line-up still unanswered")
	assert.Nil(t, overdue(t, h, 25*time.Second, id).Transmission, "the first is still in line")
	cleared := report().Transmission
	require.NotNil(t, cleared)
	assert.Contains(t, cleared.Text, "cleared for takeoff")

	assert.Empty(t, word(t, h, first.Transmission.ID, false).Timers, "and the line-up is not asked about after it")
}

// Silence about the clearance itself is the position reports' to act on, and silence
// after it the clock's. The two never both speak: one is for a clearance not known to
// be heard, the other for one that was.
func TestAClearanceIsEitherSaidAgainOrRemindedOf(t *testing.T) {
	t.Run("heard, and nothing known of the reminder", func(t *testing.T) {
		h, _ := clearedAtTheLine(t)
		going := asa583
		going.GroundspeedKts = 10 // One that stands is asked about that (departure_standing_test.go).
		h.World(seenFrom(going))
		id := towerState(t, h).Clearance.ID
		delivered(t, h, id, true)
		require.NotNil(t, overdue(t, h, readbackWindow, id).Transmission)
		silentFor(t, h, 4*time.Minute)
		require.NotNil(t, overdue(t, h, 0, id).Transmission, "the clock asks again")
		silentFor(t, h, 5*time.Minute)
		assert.Equal(t, id, towerState(t, h).Clearance.ID)
	})
	t.Run("nothing known of the clearance", func(t *testing.T) {
		h, _ := clearedAtTheLine(t)
		id := towerState(t, h).Clearance.ID
		for range 17 {
			require.Nil(t, overdue(t, h, readbackWindow, id).Transmission)
		}
		assert.Nil(t, overdue(t, h, readbackWindow, id).Transmission, "six minutes: the reports have it now")
		again := reportAfter(t, h, 0)
		require.NotNil(t, again.Transmission)
		assert.Equal(t, clearedFrom27L, again.Transmission.Text)

		second := towerState(t, h).Clearance.ID
		require.NotEqual(t, id, second)
		assert.Nil(t, overdue(t, h, readbackWindow, id).Transmission)
		assert.Nil(t, overdue(t, h, 0, second).Transmission, "not reminded of before it is heard")
		delivered(t, h, second, true)
		assert.NotNil(t, overdue(t, h, readbackWindow, second).Transmission)
	})
}

// saidTwice is a takeoff clearance said again because nothing was known of it, and
// the first then reported as played.
func saidTwice(t *testing.T) (h *scenario.Harness, second string, heard atcruntime.Result) {
	t.Helper()
	h, _ = clearedAtTheLine(t)
	first := towerState(t, h).Clearance.ID
	again := reportAfter(t, h, 6*time.Minute)
	require.NotNil(t, again.Transmission)
	heard = word(t, h, first, true)
	require.Len(t, heard.Timers, 1)
	assert.Equal(t, again.Transmission.ID+":readback", heard.Timers[0].ID, "the clearance as it stands")
	return h, again.Transmission.ID, heard
}

func TestAnEarlierClearanceThatPlayedLateIsRemindedOfOnOneClock(t *testing.T) {
	h, id, heard := saidTwice(t)
	h.Advance(readbackWindow)
	reminder, err := h.Fire(t.Context(), heard.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, reminder.Transmission)
	require.Len(t, word(t, h, reminder.Transmission.ID, true).Timers, 1)

	later := word(t, h, id, true)
	require.Len(t, later.Timers, 1, "the later one played as well")
	assert.Equal(t, heard.Timers[0].ID, later.Timers[0].ID, "which is the same clock")
	require.NotNil(t, overdue(t, h, readbackWindow, id).Transmission)
	require.NoError(t, h.Played(t.Context()))
	last := overdue(t, h, readbackWindow, id)
	assert.Nil(t, last.Transmission)
	assert.Equal(t, "tower_readback_unacknowledged", last.NoActionReason, "two reminders, and not two more")
}

func TestAClearanceReadBackIsNotRemindedOfWhenEitherOneIsReportedLate(t *testing.T) {
	readBack := func(t *testing.T, h *scenario.Harness) {
		t.Helper()
		_, err := h.Pilot(t.Context(), "cleared for takeoff runway two seven left, test one two three")
		require.NoError(t, err)
		require.True(t, towerState(t, h).Clearance.ReadBack)
	}
	t.Run("the first known to have played, then read back", func(t *testing.T) {
		h, id, _ := saidTwice(t)
		readBack(t, h)
		assert.Empty(t, word(t, h, id, true).Timers)
		assert.Nil(t, overdue(t, h, readbackWindow, id).Transmission)
	})
	t.Run("read back before either is known to have played", func(t *testing.T) {
		h, _ := clearedAtTheLine(t)
		first := towerState(t, h).Clearance.ID
		id := reportAfter(t, h, 6*time.Minute).Transmission.ID
		readBack(t, h)
		for _, played := range []string{first, id} {
			assert.Empty(t, word(t, h, played, true).Timers)
			assert.Nil(t, overdue(t, h, readbackWindow, played).Transmission)
		}
	})
}
