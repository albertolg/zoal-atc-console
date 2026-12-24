package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The readback of a level, and the deadline that watches for it. Out here it
// matters more than anywhere else in the console: there is no radar to notice
// an aircraft flying a level nobody assigned.

// The window is thirty seconds because the frequency is, and the clock only
// starts when the pilot has heard the words. Nobody can be late reading back
// what they have not heard.
func TestALevelTheCockpitHasNotPlayedIsNotRemindedAbout(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	issued, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.Len(t, issued.Timers, 1)

	fired, err := h.Fire(context.Background(), issued.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, fired.Transmission)
	assert.Equal(t, "oceanic_level_not_yet_heard", fired.NoActionReason)
	require.Len(t, fired.Timers, 1, "and the clock starts again from here")
}

// A transmission of the pilot's has been captured since the deadline was set
// and is still being transcribed or judged. Reminding them now would be
// answering somebody mid-sentence.
func TestAReminderIsNotPutOverAPilotWhoIsAlreadyAnswering(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, oceanicState(t, h).Assigned)

	// The cockpit has played it, so the window is now really running.
	played, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: oceanicState(t, h).Assigned.ID, Delivered: true,
	})
	require.NoError(t, err)
	require.Len(t, played.Timers, 1)
	require.True(t, oceanicState(t, h).Assigned.Heard)

	h.Captured(9)
	fired, err := h.Fire(context.Background(), played.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, fired.Transmission)
	assert.Equal(t, "oceanic_pilot_is_already_answering", fired.NoActionReason)
	require.Len(t, fired.Timers, 1, "and the clock is restarted rather than lost")
}

// A timer this position did not set is nothing to do about, and saying something
// because a clock went off would be worse than silence.
func TestATimerThisPositionDidNotSetIsSilence(t *testing.T) {
	h := working(t, judging("radio_check", 0.94, nil))
	result, err := h.Timer(context.Background(), "center.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "oceanic_timer_not_recognised", result.NoActionReason)
}

// A readback of something this position never assigned is not guessed at.
func TestAReadbackOfNothingAssignedAsksAgain(t *testing.T) {
	h := working(t, judging("readback", 0.95, nil))
	result, err := h.Pilot(context.Background(), "climb and maintain flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, oceanicState(t, h).Assigned)
}

// The console does not know. A model that failed, timed out or answered below
// the gate has not said the readback was wrong, and treating it as wrong
// reissues a level the pilot already has every time the provider is slow.
func TestAReadbackTheConsoleCannotJudgeIsAskedAgain(t *testing.T) {
	model := &speaking{readback: readbackVerdict{Verdict: "unverified", Confidence: 0.3},
		turns: []judgementStub{
			{Intent: "level_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "37000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}},
		}}
	h := working(t, model)
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.NotContains(t, result.Transmission.Text, "negative",
		"an answer nobody trusts does not make the readback wrong")

	held := oceanicState(t, h)
	require.NotNil(t, held.Assigned)
	assert.False(t, held.Assigned.ReadBack, "the level stands")
	assert.Equal(t, 37000, held.Assigned.AltitudeFt)
}

// A reminder about a level the pilot has already read back is talking to
// nobody.
func TestAReminderAfterTheReadbackIsCompleteIsSilence(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "level_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "37000"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}},
	}}
	h := working(t, model)
	ctx := context.Background()

	_, err := h.Pilot(ctx, "request flight level three seven zero")
	require.NoError(t, err)
	require.NoError(t, h.Played(ctx))

	result, err := h.Pilot(ctx, "climb and maintain flight level three seven zero, TEST123")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "read back correctly")
	require.True(t, oceanicState(t, h).Assigned.ReadBack)

	fired, err := h.Timer(ctx, "oceanic.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, fired.Transmission)
	assert.Equal(t, "oceanic_readback_already_complete", fired.NoActionReason)
}

// Nobody is reminded on a frequency they have left. The record stands and the
// words go nowhere.
func TestAReminderToAnAircraftThatHasLeftTheFrequencyIsSilence(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	ctx := context.Background()

	_, err := h.Pilot(ctx, "request flight level three seven zero")
	require.NoError(t, err)
	require.NoError(t, h.Played(ctx))
	require.True(t, oceanicState(t, h).Assigned.Heard)

	h.Tune(shanwick)
	fired, err := h.Timer(ctx, "oceanic.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, fired.Transmission)
	assert.Equal(t, "aircraft_not_addressable_on_oceanic_frequency", fired.NoActionReason)

	h.Tune(gander)
	reminded, err := h.Timer(ctx, "oceanic.readback_overdue")
	require.NoError(t, err)
	require.NotNil(t, reminded.Transmission, "and back on the frequency the reminder is owed")
}
