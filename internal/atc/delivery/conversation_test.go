package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// "Say again" means the words did not arrive. A transmission that was
// understood but cannot be acted on gets its own answer, so the pilot does not
// repeat it.

// clearedFor issues a clearance and hands back the harness holding it, so a
// question has something to be about.
func clearedFor(t *testing.T, model *speaking) (*scenario.Harness, delivery.Clearance) {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to CYYZ, flight level two three zero")
	return h, clearance
}

func askingAbout(element string) judgementStub {
	slots := map[string]string{}
	if element != "" {
		slots["element"] = element
	}
	return judgementStub{Intent: "question", Confidence: 0.93, Slots: slots}
}

func requestForCYYZ() judgementStub {
	return judgementStub{Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}}
}

// CYOW publishes one departure position, so there is one frequency to give.
func TestAQuestionAboutTheDepartureFrequencyIsAnswered(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestForCYYZ()}}
	h, _ := clearedFor(t, model)

	model.turns = append(model.turns, askingAbout("departure_frequency"))
	result, err := h.Pilot(context.Background(), "what was the departure frequency again")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "departure frequency one two eight point one seven five")
	assert.False(t, result.Transmission.RequiresReadback, "answering a question decides nothing")
}

// Where the clearance carries no departure frequency, the answer says there is
// none rather than inventing one.
func TestAQuestionAboutAFrequencyTheConsoleDoesNotHaveIsAnsweredHonestly(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYOW", "altitude_ft": "8000"},
	}}}
	// In the fixture CYYZ publishes three Ground positions and no Departure.
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "IFR to CYOW, eight thousand")
	require.Zero(t, clearance.DepartureFrequencyHz)

	model.turns = append(model.turns, askingAbout("departure_frequency"))
	result, err := h.Pilot(context.Background(), "and the departure frequency")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "no departure frequency assigned")
	assert.NotContains(t, result.Transmission.Text, "point")
}

func TestAQuestionAboutTheAssignedAltitudeIsAnswered(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestForCYYZ()}}
	h, _ := clearedFor(t, model)

	model.turns = append(model.turns, askingAbout("altitude"))
	result, err := h.Pilot(context.Background(), "say again the altitude")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level two three zero")
}

func TestAQuestionAboutTheCodeIsAnswered(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestForCYYZ()}}
	h, clearance := clearedFor(t, model)

	model.turns = append(model.turns, askingAbout("squawk"))
	result, err := h.Pilot(context.Background(), "confirm the squawk")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "squawk "+spokenDigits(clearance.Squawk))
}

// A request for the whole clearance repeats the words it went out in, rather
// than building a second one from state that may have moved.
func TestAQuestionWithNoElementRepeatsTheWholeClearance(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestForCYYZ()}}
	h, clearance := clearedFor(t, model)

	model.turns = append(model.turns, askingAbout(""))
	result, err := h.Pilot(context.Background(), "say again my clearance")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, clearance.Text, result.Transmission.Text)
}

// A question asked before any clearance was issued is told so, not "say again".
func TestAQuestionWithNoClearanceSaysThereIsNone(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("question", 0.93, map[string]string{"element": "squawk"}),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "what was my squawk")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "no clearance issued")
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category)
}

// Answering "roger" would start another exchange and hold the shared frequency.
func TestAnAcknowledgementIsAnsweredWithNothing(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("acknowledgement", 0.95, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "roger, thanks")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "a finished exchange is allowed to finish")
	assert.NotEmpty(t, result.NoActionReason, "not transmitting is still a decision")
}

// Taxi belongs to Ground, so the answer names Ground. "Say again" would invite
// the pilot to repeat a request that was understood.
func TestARequestForAnotherRoleNamesWhoCanGrantIt(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("other_role", 0.93, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "delivery, test one two three, request taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "unable, contact Ground one two one point niner")
	assert.False(t, result.Transmission.RequiresReadback, "naming Ground approves nothing")
}

// A field with three Ground positions still gets a number. This console answers
// on all of them and nothing published says which sector applies, so it names
// the first.
func TestARedirectAtAFieldWithSeveralGroundsIsStillNamedANumber(t *testing.T) {
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model:    judging("other_role", 0.93, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "request pushback")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "unable, contact Ground one two one point six five.")
}

// A field with no Ground says so rather than naming a position it does not
// have.
func TestARedirectAtAFieldWithNoGroundSaysDeliveryOnly(t *testing.T) {
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model:    judging("other_role", 0.93, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "request taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "Delivery only")
}

// A question is answered after anything that changes what the aircraft holds.
func TestAQuestionBehindARequestDoesNotDisplaceIt(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			askingAbout("departure_frequency"),
			requestForCYYZ(),
		),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(),
		"IFR to CYYZ, flight level two three zero, and what is the departure frequency")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category,
		"the clearance is issued and the question is recorded for later")
	assert.Contains(t, alsoHeard(t, result), "question")
}
