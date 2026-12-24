package delivery_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A pilot cancelling IFR was answered as an unintelligible transmission, and
// the console went on believing it had cleared them.

func requestingCYYZAt230() judgementStub {
	return judgementStub{Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}}
}

// holding issues a clearance and hands back the harness holding it.
func holding(t *testing.T, model *speaking) (*scenario.Harness, delivery.Clearance) {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to CYYZ, flight level two three zero")
	return h, clearance
}

func cancelRecorded(t *testing.T, result atcruntime.Result) (bool, bool) {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.cancelled" {
			continue
		}
		var payload struct {
			Held bool `json:"held"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Held, true
	}
	return false, false
}

// 7110.65BB 4-2-10 b is the whole of what a controller says, and 2-1-4's note
// is why: cancelling is solely the pilot's prerogative.
func TestCancellingIFRIsReceivedRatherThanArguedWith(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, _ := holding(t, model)

	model.turns = append(model.turns, judgementStub{Intent: "cancel", Confidence: 0.96})
	result, err := h.Pilot(context.Background(), "cancel IFR, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, IFR cancellation received.", result.Transmission.Text)
	assert.False(t, result.Transmission.RequiresReadback, "there is nothing to read back")

	held, recorded := cancelRecorded(t, result)
	require.True(t, recorded)
	assert.True(t, held)
}

// Everything the console believed because of the clearance goes with it.
func TestCancellingLeavesNothingStanding(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, _ := holding(t, model)

	model.turns = append(model.turns, judgementStub{Intent: "cancel", Confidence: 0.96})
	_, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)

	state := deliveryState(t, h)
	assert.Nil(t, state.Clearance, "the aircraft is not cleared anywhere")
	assert.False(t, state.HandedToGround, "Ground is not expecting them")
	assert.False(t, state.SquawkConfirmed)
}

// The readback timer chased a pilot for a clearance they had handed back.
func TestAfterCancellingNobodyIsChasedForAReadback(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, _ := holding(t, model)

	model.turns = append(model.turns, judgementStub{Intent: "cancel", Confidence: 0.96})
	_, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)

	h.Advance(readbackWindow + time.Second)
	result, err := h.Timer(context.Background(), "delivery.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "a clearance nobody holds was asked about again")
}

// The transponder check measured a pilot against a code they had abandoned.
func TestAfterCancellingTheTransponderIsNotCheckedAgainstTheOldCode(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, clearance := holding(t, model)

	model.turns = append(model.turns, judgementStub{Intent: "cancel", Confidence: 0.96})
	_, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)

	h.World(squawking(1200))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission,
		"the code from clearance %s was still being measured against", clearance.ID)
}

// Cancelling nothing is answered plainly. The words arrived perfectly well, and
// a pilot who hears "say again" repeats them.
func TestCancellingWithNothingToCancelSaysSo(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("cancel", 0.96, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "no clearance to cancel")
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category)

	held, recorded := cancelRecorded(t, result)
	require.True(t, recorded)
	assert.False(t, held)
}

// "Unable" is not a readback and not a new request. The clearance stands: this
// controller does not withdraw one because somebody said they cannot take part
// of it, and it does not invent a different one either.
func TestUnableAsksWhatTheyCanAcceptAndChangesNothing(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, clearance := holding(t, model)

	model.turns = append(model.turns, judgementStub{
		Intent: "unable", Confidence: 0.94, Slots: map[string]string{"element": "altitude"},
	})
	result, err := h.Pilot(context.Background(), "unable flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say requested altitude")

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance, "a clearance was withdrawn because somebody said no")
	assert.Equal(t, clearance.ID, state.Clearance.ID)
}

// Said without saying which part. Asking which is the whole of the answer.
func TestUnableWithoutAnElementAsksWhichPart(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, _ := holding(t, model)

	model.turns = append(model.turns, judgementStub{Intent: "unable", Confidence: 0.94})
	result, err := h.Pilot(context.Background(), "unable")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say what you are unable")
}

// A clearance that replaces one the aircraft already holds is an amendment, and
// a pilot who has written the first one down needs to know before the words
// start (4-2-5).
func TestAClearanceThatReplacesOneIsSaidAsAnAmendment(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		requestingCYYZAt230(),
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYND", "altitude_ft": "8000"}},
	}}
	h, first := holding(t, model)

	text, second := issuedClearance(t, h, "actually, IFR to CYND, eight thousand")
	assert.True(t, second.Amended)
	assert.Contains(t, text, "amended clearance, cleared to Gatineau-Ottawa Executive airport")
	assert.NotEqual(t, first.ID, second.ID)
	assert.Equal(t, first.Squawk, second.Squawk,
		"an amendment keeps the code the aircraft was already given")
}

// Asking again for what they already hold is not an amendment. It is the same
// clearance, said again.
func TestAskingAgainIsNotAnAmendment(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230(), requestingCYYZAt230()}}
	h, first := holding(t, model)

	result, err := h.Pilot(context.Background(), "say again, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "amended")
	assert.Equal(t, first.Text, result.Transmission.Text)
}

// DAL114 held Los Angeles, asked again for "IFR to Los Angeles", and the model
// wrote Las Vegas: the clearance was amended to an airport nobody named. A
// pilot naming the destination they hold is asking for what they hold.
func TestNamingTheHeldDestinationIsNotAnAmendmentWhateverTheModelWrote(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		requestingCYYZAt230(),
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYND", "altitude_ft": "23000"}},
	}}
	h, first := holding(t, model)

	result, err := h.Pilot(context.Background(), "looking to pick up IFR to Toronto Kilo Yankee Zulu")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "amended")
	assert.Equal(t, first.Text, result.Transmission.Text)
	assert.Equal(t, first.ID, deliveryState(t, h).Clearance.ID)
}

// The same words with the other airport in them are a real request for it.
func TestNamingAnotherAirportStillAmends(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		requestingCYYZAt230(),
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYND", "altitude_ft": "8000"}},
	}}
	h, _ := holding(t, model)

	text, second := issuedClearance(t, h, "not Toronto, we want IFR to Gatineau, eight thousand")
	assert.True(t, second.Amended)
	assert.Contains(t, text, "amended clearance, cleared to Gatineau-Ottawa Executive airport")
}

// A pilot who cancels and then asks again is starting over, not amending.
func TestAClearanceAfterCancellingIsNotAnAmendment(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZAt230()}}
	h, _ := holding(t, model)

	model.turns = append(model.turns,
		judgementStub{Intent: "cancel", Confidence: 0.96},
		requestingCYYZAt230())
	_, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)

	text, again := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.False(t, again.Amended)
	assert.NotContains(t, text, "amended")
}
