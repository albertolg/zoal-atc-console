package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// G35, from the cockpit. The reminder used to answer a pilot who had already
// answered.
//
// The window is generous and the pilot was well inside it. What they were not
// inside was the console's own transcribe-and-judge time: they read a taxi
// instruction back twelve seconds into a twenty-six second window, and their
// answer committed fourteen seconds later because the model was still reading
// it. The reminder fired in the gap, at somebody who had finished speaking.
func TestTheReminderStandsDownWhileThePilotsAnswerIsStillBeingRead(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95,
		map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.Len(t, issued.Timers, 1)
	armed := issued.Timers[0]
	assert.Equal(t, uint64(1), armed.ArmedAtTurn,
		"the runtime records what the aircraft had said when the clock started")

	// The pilot keys up and reads it back. The audio is captured and stored;
	// the words do not exist yet.
	h.Captured(2)

	quiet, err := h.Fire(context.Background(), armed)
	require.NoError(t, err)
	assert.Nil(t, quiet.Transmission,
		"the pilot is mid-answer and nothing is said to them")

	require.Len(t, quiet.Timers, 1)
	assert.False(t, quiet.Timers[0].Cancel,
		"the clock restarts rather than being given up on")
	assert.Equal(t, uint64(1), quiet.Timers[0].ArmedAtTurn,
		"and it still measures from what Ground has worked: the turn in flight is the answer until it lands")

	// Nothing was given up: the instruction still stands and still wants a
	// readback.
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.False(t, state.Taxi.ReadBack)
	assert.Zero(t, state.Taxi.Reminders, "a stand-down is not a reminder")
}

// And the reminder still exists. A pilot who says nothing at all is reminded on
// the same clock as before, because nothing was captured to wait for.
func TestAPilotWhoSaidNothingIsStillReminded(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95,
		map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.Len(t, issued.Timers, 1)
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)

	result, err := h.Fire(context.Background(), issued.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify taxi instructions")
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
}

// A turn that arrived and turned out not to be the readback does not buy the
// pilot silence forever. Once the console has worked through it, the next
// deadline is armed at that turn and the reminder comes.
func TestTheReminderReturnsOnceTheTurnInFlightHasLanded(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "radio_check", Confidence: 0.95},
	}})
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.Len(t, issued.Timers, 1)
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)

	h.Captured(2)
	quiet, err := h.Fire(context.Background(), issued.Timers[0])
	require.NoError(t, err)
	require.Nil(t, quiet.Transmission)
	require.Len(t, quiet.Timers, 1)

	// The turn lands, and it was something else: a radio check.
	_, err = h.Pilot(context.Background(), "ground, radio check")
	require.NoError(t, err)

	// Ground has worked through it now, so it no longer counts as the pilot
	// answering, and the reminder is due.
	spoken, err := h.Fire(context.Background(), quiet.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, spoken.Transmission)
	assert.Contains(t, spoken.Transmission.Text, "verify taxi instructions")
}
