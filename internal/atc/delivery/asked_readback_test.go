package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Flown out of Montreal: a full, correct readback came back incorrect because
// the model took the altimeter for a missing altitude. Under the Canadian
// order only the code has to come back, so an absent level is not an
// incomplete readback, whatever the verdict calls it.
func TestAMissingElementThatNeedNotComeBackCompletesTheReadback(t *testing.T) {
	h, clearance, model := readingBack(t)

	result := saysWith(t, h, model, leftOut("altitude", "3053"),
		map[string]string{"squawk": clearance.Squawk})

	assert.Contains(t, result.Transmission.Text, "readback correct")
	assert.True(t, deliveryState(t, h).Clearance.ReadBack)
}

// The answer to "read back squawk" is held against the squawk alone. Flown out
// of Montreal, the answer to "read back altitude" was held against the whole
// clearance, found no squawk in it, and asked for one the pilot had already
// read back.
func TestTheAnswerToAnAskIsCheckedAgainstWhatWasAsked(t *testing.T) {
	h, clearance, model := readingBack(t)

	asked := saysWith(t, h, model, leftOut("squawk", clearance.Squawk), nil)
	require.Equal(t, "TEST123, read back squawk.", asked.Transmission.Text)
	assert.Equal(t, "squawk", deliveryState(t, h).Clearance.AskedFor)

	result := saysWith(t, h, model, readbackVerdict{},
		map[string]string{"squawk": clearance.Squawk})
	assert.Contains(t, result.Transmission.Text, "readback correct")

	require.NotEmpty(t, model.checked)
	last := model.checked[len(model.checked)-1]
	assert.Contains(t, last, `"controller_said":"TEST123, squawk `,
		"the check is the element, not the clearance")
	assert.Contains(t, last, `"must_be_read_back":"squawk"`)
}

// "Squawk 1426" in answer to "read back squawk" is the readback. Flown out of
// Montreal it was heard as a report of the code and answered "roger", and the
// clearance was read to the pilot in full a minute later.
func TestTheCodeSaidAfterAnAskCompletesTheReadback(t *testing.T) {
	h, clearance, model := readingBack(t)
	saysWith(t, h, model, leftOut("squawk", clearance.Squawk), nil)

	model.turns = append(model.turns, judgementStub{
		Intent: "squawk_report", Confidence: 0.98,
		Slots: map[string]string{"squawk": clearance.Squawk},
	})
	result, err := h.Pilot(context.Background(), "squawk "+clearance.Squawk+", test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "readback correct")
	assert.True(t, deliveryState(t, h).Clearance.ReadBack)
}

// A pilot who owes one element is reminded of that element, not read the
// whole clearance again from the top.
func TestAReminderAfterAnAskAsksForTheElement(t *testing.T) {
	h, clearance, model := readingBack(t)
	delivered(t, h, clearance.ID)
	saysWith(t, h, model, leftOut("squawk", clearance.Squawk), nil)

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), clearance.ID+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, read back squawk.", result.Transmission.Text)
}
