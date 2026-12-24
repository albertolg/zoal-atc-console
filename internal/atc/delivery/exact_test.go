package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// What a clearance has to come back with, and the difference between a pilot
// who got it wrong and a transcriber that dropped a digit.
//
// Both used to produce "negative" and the entire clearance again. So did a
// model that filled no slot at all, which is a readback that was perfectly
// correct being refused because nothing had been extracted from it.

// readingBack issues a clearance at Ottawa and hands back the harness, the
// clearance and the model, so a scenario can decide what the pilot says next.
func readingBack(t *testing.T) (*scenario.Harness, delivery.Clearance, *speaking) {
	t.Helper()
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "29000"},
	}}}
	h := ottawa(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two niner zero")
	return h, clearance, model
}

// saysWith runs one readback the shared check reached this verdict about.
func saysWith(t *testing.T, h *scenario.Harness, model *speaking, verdict readbackVerdict, slots map[string]string) atcruntime.Result {
	t.Helper()
	model.readback = verdict
	model.turns = append(model.turns, judgementStub{
		Intent: "readback", Confidence: 0.95, Slots: slots,
	})
	// The words carry the code the slots say came back, because the shared
	// check reads the words for it whatever the model's verdict.
	words := "readback, test one two three"
	if code := slots["squawk"]; code != "" {
		words = "readback, squawk " + code + ", test one two three"
	}
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result
}

// The finding as it happened. Whisper rendered "flight level two niner zero" as
// "flight level 2900", the model reported 2900, and the console answered with
// the whole clearance again because 2900 is not 29000.
//
// It is still not 29000 and the pilot is still corrected — 2-4-3 wants the item
// to be correct and this console cannot tell a dropped digit from a pilot who
// said two thousand nine hundred. What changed is the size of the answer.
func TestATranscribedLevelThatLostADigitIsCorrectedOnTheLevelAlone(t *testing.T) {
	h, _, model := readingBack(t)

	result := saysWith(t, h, model, readBackWrongly("altitude", "29000", "2900"),
		map[string]string{"squawk": clearanceCode(t, h), "altitude_ft": "2900"})

	assert.Equal(t, "TEST123, negative, climb and maintain flight level two niner zero.",
		result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "cleared to")
	assert.NotContains(t, result.Transmission.Text, "squawk")
	assert.Equal(t, "altitude", rejectedElement(t, result))
}

// Asking is bounded. A model that never fills the slot would otherwise ask
// forever, and the pilot would never get off the frequency.
func TestAskingForAMissingElementIsBoundedAndThenRecorded(t *testing.T) {
	h, clearance, model := readingBack(t)

	missing := leftOut("squawk", clearance.Squawk)
	for ask := 1; ask <= 2; ask++ {
		result := saysWith(t, h, model, missing, nil)
		assert.Equal(t, "TEST123, read back squawk.", result.Transmission.Text, "ask %d", ask)
	}

	result := saysWith(t, h, model, missing, nil)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text,
		"received is what this is; it is not readback correct")

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, clearance.ID, state.Clearance.ID)
	assert.False(t, state.Clearance.ReadBack, "it was never read back")
	assert.True(t, state.Clearance.Unacknowledged,
		"and nothing downstream may read the clearance as accepted")
	assert.False(t, state.HandedToGround)
}

// The limit was ignored entirely. A pilot who reads back a clearance to the
// wrong airport has written down a flight to somewhere nobody cleared them.
func TestAReadbackToTheWrongAirportIsCorrected(t *testing.T) {
	h, clearance, model := readingBack(t)

	result := saysWith(t, h, model, readBackWrongly("destination", "CYYZ", "CYUL"),
		map[string]string{
			"squawk": clearance.Squawk, "altitude_ft": "29000", "destination_icao": "CYUL",
		})

	assert.Equal(t, "TEST123, negative, cleared to Toronto Lester B Pearson Intl airport.",
		result.Transmission.Text)
	assert.Equal(t, "destination", rejectedElement(t, result))
}

// Naming the limit is not required by either order — the controller's duty is
// that what came back is correct, not that everything came back.
func TestAReadbackThatNamesNoAirportIsStillComplete(t *testing.T) {
	h, clearance, model := readingBack(t)

	result := saysWith(t, h, model, leftOut("destination", "CYYZ"), map[string]string{
		"squawk": clearance.Squawk, "altitude_ft": "29000",
	})

	assert.Contains(t, result.Transmission.Text, "readback correct")
	assert.True(t, deliveryState(t, h).Clearance.ReadBack)
}

// Said wrongly outranks not said at all. One of them is a pilot flying on a
// clearance nobody gave them; the other has not finished talking.
func TestAWrongElementIsAnsweredBeforeAMissingOne(t *testing.T) {
	h, _, model := readingBack(t)

	// The code is wrong and the level is absent. Which of those the shared
	// check reports is its decision — a value said wrongly outranks one not
	// said, and that rule lives in its prompt. What this proves is Delivery's
	// half: told an element was said wrongly, it corrects that element rather
	// than asking for the one that is also missing.
	result := saysWith(t, h, model, readBackWrongly("squawk", clearanceCode(t, h), "1234"),
		map[string]string{"squawk": "1234"})

	assert.Contains(t, result.Transmission.Text, "negative, squawk")
	assert.Equal(t, "squawk", rejectedElement(t, result))
}

// A correction sets its own deadline and the old one is still in flight.
// Firing it would chase a pilot about a clearance they heard seconds ago.
func TestTheDeadlineFromASupersededClearanceRemindsNobody(t *testing.T) {
	h, first, model := readingBack(t)
	saysWith(t, h, model, readBackWrongly("squawk", first.Squawk, "1234"),
		map[string]string{"squawk": "1234", "altitude_ft": "29000"})

	corrected := deliveryState(t, h).Clearance
	require.NotNil(t, corrected)
	require.NotEqual(t, first.ID, corrected.ID)

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), first.ID+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_readback_timer_superseded", result.NoActionReason)
	assert.Zero(t, deliveryState(t, h).Clearance.Reminders,
		"a stale deadline must not spend a reminder either")
}

// The deadline the correction set does remind, on the clearance that stands.
func TestTheDeadlineTheCorrectionSetStillReminds(t *testing.T) {
	h, first, model := readingBack(t)
	saysWith(t, h, model, readBackWrongly("squawk", first.Squawk, "1234"),
		map[string]string{"squawk": "1234", "altitude_ft": "29000"})
	corrected := deliveryState(t, h).Clearance
	delivered(t, h, corrected.ID)

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), corrected.ID+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify clearance readback")
}

// TC AIM RAC 6.1 takes the code as the acknowledgement for an ordinary
// clearance and wants the level back when ATC has amended it. Delivery could not
// tell the two apart until a clearance recorded that it replaced one.
func TestAnAmendedClearanceWantsItsLevelBackUnderTheCanadianOrder(t *testing.T) {
	h, first, model := readingBack(t)
	model.turns = append(model.turns, correctReadback(first))
	_, err := h.Pilot(context.Background(), "cleared to CYYZ, flight level two niner zero, squawk "+first.Squawk)
	require.NoError(t, err)

	h.Advance(readbackWindow)
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "15000"},
	})
	_, amended := issuedClearance(t, h, "request one five thousand instead")
	require.True(t, amended.Amended)

	result := saysWith(t, h, model, leftOut("altitude", "15000"),
		map[string]string{"squawk": amended.Squawk})
	assert.Equal(t, "TEST123, read back altitude.", result.Transmission.Text)
}

// clearanceCode reads the code off the clearance in force, so a scenario does
// not have to know how it was derived.
func clearanceCode(t *testing.T, h *scenario.Harness) string {
	t.Helper()
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	return state.Clearance.Squawk
}
