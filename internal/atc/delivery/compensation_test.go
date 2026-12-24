package delivery_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// What happens to a transmission the aircraft never received.
//
// One of the five used to be undone. The other four committed the moment they
// were spoken: a handoff moved an aircraft that never heard the frequency, a
// question spent the one prompt this controller allows on nobody, a reminder
// spent one of two the same way, and a correction withdrew a clearance the
// pilot already had because one digit of the readback was wrong.

// failing reports the radio failing to deliver one transmission.
func failing(t *testing.T, h *scenario.Harness, id string) {
	t.Helper()
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: id, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
}

func delivered(t *testing.T, h *scenario.Harness, id string) {
	t.Helper()
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: id, Delivered: true,
	})
	require.NoError(t, err)
}

// A pilot who reads one digit back wrongly and then does not hear the
// correction still holds the clearance they read back. Withdrawing it left them
// with nothing, over a digit.
func TestACorrectionThatNeverArrivesLeavesTheClearanceStanding(t *testing.T) {
	h, first, model := readingBack(t)
	delivered(t, h, first.ID)

	model.turns = append(model.turns, judgementStub{
		Intent: "readback", Confidence: 0.95,
		Slots: map[string]string{"squawk": "1234", "altitude_ft": "29000"},
	})
	result, err := h.Pilot(context.Background(), "squawk one two three four")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	correction := result.Transmission.ID
	require.NotEqual(t, first.ID, correction)

	failing(t, h, correction)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance, "the aircraft still has the clearance it read back")
	assert.Equal(t, first.ID, state.Clearance.ID)
	assert.Equal(t, first.Squawk, state.Clearance.Squawk)
	assert.True(t, state.Clearance.Heard, "and it had already heard it")
}

// The first clearance is different: an aircraft that never received one was
// never cleared, and there is nothing behind it to fall back to.
func TestAFirstClearanceThatNeverArrivesIsStillWithdrawn(t *testing.T) {
	h, clearance, _ := readingBack(t)

	failing(t, h, clearance.ID)

	assert.Nil(t, deliveryState(t, h).Clearance)
}

// An amendment nobody heard leaves the aircraft on the clearance it has, not on
// nothing. It is the same shape as a correction and used to be the same bug.
func TestAnAmendmentThatNeverArrivesLeavesTheOriginalStanding(t *testing.T) {
	h, first, model := readingBack(t)
	delivered(t, h, first.ID)

	h.Advance(readbackWindow)
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "15000"},
	})
	_, amended := issuedClearance(t, h, "request one five thousand instead")
	require.True(t, amended.Amended)

	failing(t, h, amended.ID)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, first.ID, state.Clearance.ID)
	assert.Equal(t, 29000, state.Clearance.AltitudeFt,
		"they are still flying the level they were cleared to")
}

// "Contact Ground" that never arrives leaves the aircraft on this frequency.
// Marking it handed off is how an aircraft ends up being worked by nobody.
func TestAHandoffThatNeverArrivesDoesNotTransferTheAircraft(t *testing.T) {
	h, clearance, model := readingBack(t)
	model.turns = append(model.turns, correctReadback(clearance))
	result, err := h.Pilot(context.Background(),
		"cleared to CYYZ, flight level two niner zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.True(t, deliveryState(t, h).HandedToGround)

	failing(t, h, result.Transmission.ID)

	assert.False(t, deliveryState(t, h).HandedToGround,
		"a pilot who never heard the frequency is still on this one")
}

// D-1 (docs/architecture/exploration.md). A pilot who never heard "contact
// Ground" asks for it again, and what they get is the handoff: the aircraft
// is sent to Ground, and the cockpit is offered Ground's channel. Recited as an
// advisory, it left the record saying the aircraft was still here and a pilot
// flying by button with no way to reach Ground.
func TestSayAgainForAnUnheardHandoffHandsTheAircraftOver(t *testing.T) {
	ctx := context.Background()
	var lastSaid string
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ", CruiseAltitudeFt: 23000}),
		Exchanges: contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
			return []contract.Exchange{{By: contract.RoleDelivery, Controller: lastSaid}}, nil
		}),
	})
	cleared, err := h.Press(ctx, "clearance_ifr")
	require.NoError(t, err)
	delivered(t, h, cleared.Transmission.ID)
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	handoff, err := h.Press(ctx, key)
	require.NoError(t, err)
	require.Contains(t, handoff.Transmission.Text, "Contact Ground")
	lastSaid = handoff.Transmission.Text
	failing(t, h, handoff.Transmission.ID)
	require.False(t, deliveryState(t, h).HandedToGround)

	again, err := h.Press(ctx, contract.SayAgainKey)
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "Contact Ground")
	assert.True(t, deliveryState(t, h).HandedToGround, "the repeated handoff is the handoff")
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, groundChannel, menu.NextFrequencyHz, "the cockpit is offered the channel it was told")
	assert.Empty(t, again.Coordination, "Ground was told once, when the readback was correct")
}

// This controller asks about a transponder once. A question nobody was asked
// must not be the one it spends.
func TestASquawkQueryThatNeverArrivesDoesNotSpendThePrompt(t *testing.T) {
	h, clearance := accepted(t)

	h.Advance(3 * time.Minute)
	result, err := h.World(squawking(1200)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Equal(t, uint8(1), deliveryState(t, h).SquawkPrompts)

	failing(t, h, result.Transmission.ID)
	assert.Zero(t, deliveryState(t, h).SquawkPrompts, "the pilot was never asked")

	// And the question can be asked again, which is the point of giving it back.
	asked, err := h.World(squawking(1200)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Contains(t, asked.Transmission.Text, spokenDigits(clearance.Squawk))
}

// Two reminders, and a reminder nobody heard is not one of them.
func TestAReminderThatNeverArrivesDoesNotSpendOne(t *testing.T) {
	h, clearance, _ := readingBack(t)
	delivered(t, h, clearance.ID)

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), clearance.ID+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Equal(t, uint8(1), deliveryState(t, h).Clearance.Reminders)

	failing(t, h, result.Transmission.ID)

	assert.Zero(t, deliveryState(t, h).Clearance.Reminders,
		"nobody was reminded, so no reminder was spent")
}

// Every stream here delivers at least once, so the same result arrives twice.
// Compensating twice would take back two reminders for one failure.
func TestTheSameFailureArrivingTwiceCompensatesOnce(t *testing.T) {
	h, clearance, _ := readingBack(t)
	delivered(t, h, clearance.ID)
	for reminder := 1; reminder <= 2; reminder++ {
		_, err := h.Advance(readbackWindow).
			TimerID(context.Background(), clearance.ID+":readback", "delivery.readback_overdue")
		require.NoError(t, err)
	}
	require.Equal(t, uint8(2), deliveryState(t, h).Clearance.Reminders)

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), clearance.ID+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	require.Nil(t, result.Transmission, "the reminders are spent")

	// The second reminder's own failure, arriving twice.
	failed := lastReminderID(t, h)
	failing(t, h, failed)
	once := deliveryState(t, h).Clearance.Reminders
	failing(t, h, failed)
	assert.Equal(t, once, deliveryState(t, h).Clearance.Reminders,
		"the second result is about a transmission already settled")
}

// A result that arrives after the transmission was confirmed is about something
// already settled, and must not undo it.
func TestAFailureAfterDeliveryDoesNotUndoWhatArrived(t *testing.T) {
	h, clearance, _ := readingBack(t)
	delivered(t, h, clearance.ID)

	failing(t, h, clearance.ID)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance, "it was delivered; a later failure is stale")
	assert.True(t, state.Clearance.Heard)
}

// A flight session that ended takes its outstanding transmissions with it. A
// result arriving afterwards is about an aircraft that is not the one in front
// of this controller, and compensating it would edit the new flight's state.
func TestASessionThatEndsForgetsWhatItWasWaitingOn(t *testing.T) {
	h, clearance, _ := readingBack(t)
	require.NotEmpty(t, deliveryState(t, h).Pending)

	_, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	require.Empty(t, deliveryState(t, h).Pending)

	failing(t, h, clearance.ID)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// A result for something that changed nothing — a say-again, an advisory — is
// recorded and decides nothing.
func TestAResultForATransmissionThatChangedNothingIsJustRecorded(t *testing.T) {
	h := ottawa(t, judging("radio_check", 0.95, nil))
	result, err := h.Pilot(context.Background(), "delivery, how do you read")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	failing(t, h, result.Transmission.ID)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// lastReminderID is the transmission the most recent reminder went out as.
func lastReminderID(t *testing.T, h *scenario.Harness) string {
	t.Helper()
	state := deliveryState(t, h)
	require.NotEmpty(t, state.Pending, "a reminder should be waiting on the radio")
	return state.Pending[len(state.Pending)-1].ID
}
