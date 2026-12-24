package delivery_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// cleared runs the request half of a clearance, so the scenarios below start
// where a pilot with a clearance in their hand starts. The model is returned
// with it: the turns a scenario adds afterwards can then name the code the
// controller actually assigned.
func cleared(t *testing.T) (*scenario.Harness, delivery.Clearance, *speaking) {
	t.Helper()
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}}
	h := ottawa(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	return h, clearance, model
}

// accepted is a whole clearance: issued, read back correctly and confirmed.
func accepted(t *testing.T) (*scenario.Harness, delivery.Clearance) {
	t.Helper()
	h, clearance, model := cleared(t)
	model.turns = append(model.turns, correctReadback(clearance))
	_, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, flight level two three zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.True(t, deliveryState(t, h).Clearance.ReadBack)
	return h, clearance
}

func TestCorrectReadbackConfirmsTheClearanceAndHandsOffToGround(t *testing.T) {
	h, clearance, model := cleared(t)
	model.turns = append(model.turns, correctReadback(clearance))

	result, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, flight level two three zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct. Contact Ground one two one point niner "+
		"when ready to taxi.", result.Transmission.Text)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)

	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "delivery.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleDelivery, result.Coordination[0].From)
	assert.Equal(t, contract.RoleGround, result.Coordination[0].To)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, state.Clearance.ReadBack)
	assert.True(t, state.HandedToGround)
}

// The correction is the element, not the clearance. "Negative, squawk one five
// four one" is what a controller says to somebody who transposed two digits.
func TestReadbackWithTheWrongCodeIsCorrectedOnTheCode(t *testing.T) {
	h, clearance, model := cleared(t)
	model.readback = readBackWrongly("squawk", clearance.Squawk, "1234")
	model.turns = append(model.turns, judgementStub{
		Intent: "readback", Confidence: 0.95,
		Slots: map[string]string{"squawk": "1234", "altitude_ft": "23000"},
	})

	result, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, flight level two three zero, squawk one two three four")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.Equal(t, "TEST123, negative, squawk "+spokenDigits(clearance.Squawk)+".",
		result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "cleared to",
		"a pilot who got the code wrong does not need the whole clearance again")

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.False(t, state.Clearance.ReadBack)
	assert.NotEqual(t, clearance.ID, state.Clearance.ID, "the correction is its own transmission")
	assert.Equal(t, clearance.Squawk, state.Clearance.Squawk, "and the same clearance")
	assert.Equal(t, clearance.Text, state.Clearance.Text)
}

func TestReadbackWithTheWrongAltitudeIsCorrected(t *testing.T) {
	h, clearance, model := cleared(t)
	model.readback = readBackWrongly("altitude", "23000", "25000")
	model.turns = append(model.turns, judgementStub{
		Intent: "readback", Confidence: 0.95,
		Slots: map[string]string{"squawk": clearance.Squawk, "altitude_ft": "25000"},
	})

	result, err := h.Pilot(context.Background(),
		"cleared to CYYZ, flight level two five zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative, climb and maintain flight level two three zero.",
		result.Transmission.Text)
	assert.Equal(t, "altitude", rejectedElement(t, result))
	assert.False(t, deliveryState(t, h).Clearance.ReadBack)
}

// A code that never came back is not a wrong code. The pilot is asked for it,
// and told nothing about what they did say — which was correct.
func TestReadbackThatNamesNoCodeIsAskedForOne(t *testing.T) {
	h, clearance, model := cleared(t)
	model.readback = leftOut("squawk", clearance.Squawk)
	model.turns = append(model.turns, judgementStub{
		Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"},
	})

	result, err := h.Pilot(context.Background(), "roger, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, read back squawk.", result.Transmission.Text)
	assert.Empty(t, rejectedElement(t, result), "nothing was read back wrongly")

	state := deliveryState(t, h)
	assert.False(t, state.Clearance.ReadBack)
	assert.Equal(t, clearance.ID, state.Clearance.ID, "nothing was reissued")
	assert.Equal(t, uint8(1), state.Clearance.Asked)
}

func TestReadbackWithNothingOutstandingIsNotGuessedAt(t *testing.T) {
	h := ottawa(t, judging("readback", 0.95, map[string]string{"squawk": "4231"}))

	result, err := h.Pilot(context.Background(), "squawk four two three one, roger")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

func TestHandoffNamesTheFirstChannelWhereTheFieldWorksSeveralGroundPositions(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYOW", "altitude_ft": "8000"},
	}}}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
	})
	_, clearance := issuedClearance(t, h, "IFR to CYOW, eight thousand")
	model.turns = append(model.turns, correctReadback(clearance))

	result, err := h.Pilot(context.Background(), "cleared to CYOW, eight thousand, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct. Contact Ground one two one point six five "+
		"when ready to taxi.", result.Transmission.Text)
	// Toronto works three Ground positions, and with nothing published to say
	// which of them works this aircraft it is the first. The departure
	// frequency is absent for a different reason entirely: this fixture
	// publishes no Departure position at all, and a field with nobody to name
	// still names nobody.
	assert.Zero(t, clearance.DepartureFrequencyHz)
	assert.True(t, deliveryState(t, h).HandedToGround)
}

func TestFieldWithNoGroundPositionOnlyConfirmsTheReadback(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYOW", "altitude_ft": "8000"},
	}}}
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
	})
	_, clearance := issuedClearance(t, h, "IFR to CYOW, eight thousand")
	model.turns = append(model.turns, correctReadback(clearance))

	result, err := h.Pilot(context.Background(), "cleared to CYOW, eight thousand, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct.", result.Transmission.Text)
	assert.Empty(t, result.Coordination, "there is nobody at this field to hand off to")
	assert.False(t, deliveryState(t, h).HandedToGround)
}

func TestOverdueReadbackIsAskedAboutTwiceAndThenLeftStanding(t *testing.T) {
	h, clearance, _ := cleared(t)
	delivered(t, h, clearance.ID)

	for reminder := 1; reminder <= 2; reminder++ {
		result, err := h.Advance(readbackWindow).
			TimerID(context.Background(), clearance.ID+":readback", "delivery.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d", reminder)
		assert.Contains(t, result.Transmission.Text, "verify clearance readback. cleared to Toronto")
		assert.Empty(t, result.Timers, "the reminder has not finished playing")

		confirmed, err := h.Delivery(context.Background(), contract.DeliveryResult{
			TransmissionID: result.Transmission.ID, Delivered: true,
		})
		require.NoError(t, err)
		require.Len(t, confirmed.Timers, 1)
		assert.False(t, confirmed.Timers[0].Cancel)
	}

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), clearance.ID+":readback", "delivery.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_readback_unacknowledged", result.NoActionReason)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, clearance.ID, state.Clearance.ID, "the clearance still stands")
	assert.Equal(t, uint8(2), state.Clearance.Reminders)
}

func TestClearanceTheAircraftNeverReceivedIsWithdrawn(t *testing.T) {
	h, clearance, _ := cleared(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_clearance_not_delivered", result.NoActionReason)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)

	state := deliveryState(t, h)
	assert.Nil(t, state.Clearance, "a clearance nobody heard was never issued")
	assert.Equal(t, "aircraft_not_addressable", state.LastDeliveryFailure)
}

func TestDeliveredClearanceIsRecordedAsHeard(t *testing.T) {
	h, clearance, _ := cleared(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "delivery_clearance_delivered", result.NoActionReason)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, state.Clearance.Heard)
	assert.False(t, state.Clearance.ReadBack, "heard is not the same as read back")
}

func TestTransponderShowingTheAssignedCodeIsRecordedWithoutTransmitting(t *testing.T) {
	h, clearance := accepted(t)
	code, err := strconv.Atoi(clearance.Squawk)
	require.NoError(t, err)

	result, err := h.World(squawking(code)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_squawk_confirmed", result.NoActionReason)
	assert.True(t, deliveryState(t, h).SquawkConfirmed)
}

func TestWrongTransponderCodeIsQueriedOnceOnly(t *testing.T) {
	h, clearance := accepted(t)

	// Out of LaGuardia on 24 October "verify squawk" came two seconds after
	// "readback correct", at the gate, with the code still on 2000. A pilot is
	// given the time to set it.
	early, err := h.World(squawking(1200)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, early.Transmission)
	assert.Equal(t, "delivery_squawk_being_set", early.NoActionReason)

	h.Advance(3 * time.Minute)
	result, err := h.World(squawking(1200)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, verify squawk "+spokenDigits(clearance.Squawk)+".",
		result.Transmission.Text)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "a controller asks about a transponder once")
	assert.Equal(t, "delivery_squawk_unverified", again.NoActionReason)
}

func TestTransponderIsNotQueriedBeforeTheClearanceIsAccepted(t *testing.T) {
	h, _, _ := cleared(t)

	result, err := h.World(squawking(1200)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_clearance_not_read_back", result.NoActionReason)
}

func TestNoReportedCodeIsNotEvidenceOfAnything(t *testing.T) {
	h, _ := accepted(t)

	result, err := h.World(squawking(0)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_no_transponder_code_reported", result.NoActionReason)
	assert.False(t, deliveryState(t, h).SquawkConfirmed)
}

func TestPilotReportingTheWrongCodeIsCorrected(t *testing.T) {
	h, clearance, model := cleared(t)
	model.turns = append(model.turns, judgementStub{
		Intent: "squawk_report", Confidence: 0.94, Slots: map[string]string{"squawk": "1200"},
	})

	result, err := h.Pilot(context.Background(), "squawking one two zero zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative, squawk "+spokenDigits(clearance.Squawk)+".",
		result.Transmission.Text)
	assert.False(t, deliveryState(t, h).SquawkConfirmed)
}

func TestPilotReportingTheAssignedCodeConfirmsIt(t *testing.T) {
	h, clearance, model := cleared(t)
	model.turns = append(model.turns, judgementStub{
		Intent: "squawk_report", Confidence: 0.94, Slots: map[string]string{"squawk": clearance.Squawk},
	})

	result, err := h.Pilot(context.Background(), "squawking "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
	assert.True(t, deliveryState(t, h).SquawkConfirmed)
}

func TestCoordinationIsRecordedAndDecidesNothing(t *testing.T) {
	h, _, _ := cleared(t)

	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleDelivery,
		Payload: []byte(`{"purpose":"clearance"}`),
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_coordination_recorded", result.NoActionReason)
	assert.Equal(t, "ground.handoff", deliveryState(t, h).LastCoordination)
}

func TestDuplicateInputDoesNotRepeatDeliveryEffects(t *testing.T) {
	calls := 0
	language := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{
			RequestID: request.ID,
			Text:      `{"intent":"clearance_request","confidence":0.95,"slots":{"destination_icao":"CYYZ","altitude_ft":"23000"}}`,
		}, nil
	})
	h := ottawa(t, language)

	input := contract.Input{
		EventID: "same-turn", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: deliveryChannel},
		Station:    contract.StationView{ID: "CYOW_DEL", Facility: "CYOW", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
		Transcript: &contract.Transcript{Text: "IFR to CYYZ, flight level two three zero", Confidence: 1, TurnID: "same-turn"},
	}
	first, second, err := h.Twice(context.Background(), input)
	require.NoError(t, err)

	scenario.AssertRepeated(t, first, second)
	assert.Equal(t, 1, calls, "a replayed turn must not rerun policy")
}

func TestCatalogNamesEveryGapItLeaves(t *testing.T) {
	seen := map[string]bool{}
	for _, entry := range delivery.UseCases() {
		assert.False(t, seen[entry.ID], "duplicate use case id %s", entry.ID)
		seen[entry.ID] = true
		assert.NotEmpty(t, entry.Description)
		if !entry.Implemented {
			assert.NotEmpty(t, entry.Note, "%s is not implemented and says nothing about why", entry.ID)
		}
	}
	assert.NotEmpty(t, seen)
}

func TestDeliveryStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := delivery.New(delivery.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "ground.taxi_instruction_issued", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Delivery must refuse to reduce another controller's event")
}

// Told "negative, squawk one three four six", the pilot says the code, and that
// completes the readback. Flown at CYYZ it was answered "roger": the clearance
// was never confirmed and the pilot was never sent to Ground.
func TestTheCodeSaidBackAfterASquawkCorrectionCompletesTheReadback(t *testing.T) {
	h, clearance, model := cleared(t)
	model.readback = readBackWrongly("squawk", clearance.Squawk, "1234")
	model.turns = append(model.turns,
		judgementStub{Intent: "readback", Confidence: 0.95,
			Slots: map[string]string{"squawk": "1234", "altitude_ft": "23000"}},
		judgementStub{Intent: "squawk_report", Confidence: 0.94,
			Slots: map[string]string{"squawk": clearance.Squawk}},
	)
	corrected, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, flight level two three zero, squawk one two three four")
	require.NoError(t, err)
	require.Contains(t, corrected.Transmission.Text, "negative, squawk")

	result, err := h.Pilot(context.Background(), "squawk "+clearance.Squawk+", test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "readback correct. Contact Ground")
	state := deliveryState(t, h)
	assert.True(t, state.Clearance.ReadBack)
	assert.True(t, state.HandedToGround)
}
