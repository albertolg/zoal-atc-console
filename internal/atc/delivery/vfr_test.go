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

// What a VFR pilot asked for, and what became of it.
//
// Every VFR request produced the same three sentences and nothing was written
// down about the flight. A later one was always a repeat, so a pilot who had
// been flying circuits and now wanted to leave to the north was told they
// already had what they were asking for.

// flyingVFR is Delivery at Ottawa hearing VFR requests.
func flyingVFR(t *testing.T, turns ...judgementStub) (*scenario.Harness, *speaking) {
	t.Helper()
	model := &speaking{turns: turns}
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	}), model
}

func vfrRequest(slots map[string]string) judgementStub {
	return judgementStub{Intent: "vfr_request", Confidence: 0.95, Slots: slots}
}

// A pilot leaving the area gets the departure controller, which is what the
// frequency is for.
func TestADepartingVFRFlightIsRecordedAndSentToDeparture(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{"vfr": "departing"}))

	text, clearance := issuedClearance(t, h, "VFR to the north, request squawk")
	assert.Equal(t, delivery.VFRDeparting, clearance.VFR)
	assert.Contains(t, text, "departure frequency one two eight point one seven five")
}

// An aircraft staying in the circuit is not going to Departure, and naming a
// controller they will never call is one more thing to get wrong.
func TestALocalVFRFlightIsNotSentToDeparture(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{"vfr": "local"}))

	text, clearance := issuedClearance(t, h, "request squawk, staying in the circuit")
	assert.Equal(t, delivery.VFRLocal, clearance.VFR)
	assert.NotContains(t, text, "departure frequency")
	assert.Contains(t, text, "squawk", "they still get a code and the altimeter")
	assert.Zero(t, clearance.DepartureFrequencyHz)
}

// A pilot who did not say gets the ordinary answer. Withholding the frequency
// from everybody who did not answer a question nobody asked is worse.
func TestAVFRRequestThatSaysNeitherStillGetsTheOrdinaryAnswer(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(nil))

	text, clearance := issuedClearance(t, h, "request VFR squawk")
	assert.Empty(t, string(clearance.VFR))
	assert.Contains(t, text, "departure frequency")
}

// The finding: a pilot who was doing circuits and now wants to leave is not
// repeating themselves.
func TestChangingFromCircuitsToADepartureIsANewRequest(t *testing.T) {
	h, model := flyingVFR(t, vfrRequest(map[string]string{"vfr": "local"}))
	_, circuits := issuedClearance(t, h, "request squawk, staying in the circuit")
	require.Equal(t, delivery.VFRLocal, circuits.VFR)

	h.Advance(time.Minute)
	model.turns = append(model.turns, vfrRequest(map[string]string{"vfr": "departing"}))
	text, leaving := issuedClearance(t, h, "we would like to depart to the north now")

	assert.Equal(t, delivery.VFRDeparting, leaving.VFR)
	assert.NotEqual(t, circuits.ID, leaving.ID, "a different flight, answered as one")
	assert.Contains(t, text, "departure frequency")
}

// The same request twice is still the same request, and answering it with a
// second code would be worse than answering it with the first one again.
func TestTheSameVFRRequestTwiceIsStillARepeat(t *testing.T) {
	h, model := flyingVFR(t, vfrRequest(map[string]string{"vfr": "local"}))
	_, first := issuedClearance(t, h, "request squawk, staying in the circuit")

	h.Advance(time.Minute)
	model.turns = append(model.turns, vfrRequest(map[string]string{"vfr": "local"}))
	_, again := issuedClearance(t, h, "say again our squawk")

	assert.Equal(t, first.ID, again.ID)
	assert.Equal(t, first.Squawk, again.Squawk)
}

// A VFR flight going somewhere is going somewhere, and the strip says so. It is
// not a clearance limit — nobody is cleared anywhere VFR — but it is what the
// flight is.
func TestADepartingVFRFlightRecordsWhereItIsGoing(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{
		"vfr": "departing", "destination_icao": "CYYZ",
	}))

	text, clearance := issuedClearance(t, h, "VFR to CYYZ, request squawk")
	assert.Equal(t, "CYYZ", clearance.DestinationICAO)
	assert.NotContains(t, text, "cleared to",
		"a VFR departure clears nobody to anywhere")
}

// A VFR request naming a different destination is a different request.
func TestAVFRFlightChangingWhereItIsGoingIsANewRequest(t *testing.T) {
	h, model := flyingVFR(t, vfrRequest(map[string]string{
		"vfr": "departing", "destination_icao": "CYYZ",
	}))
	_, first := issuedClearance(t, h, "VFR to CYYZ, request squawk")

	h.Advance(time.Minute)
	model.turns = append(model.turns, vfrRequest(map[string]string{
		"vfr": "departing", "destination_icao": "CYND",
	}))
	_, changed := issuedClearance(t, h, "make that CYND")

	assert.NotEqual(t, first.ID, changed.ID)
	assert.Equal(t, "CYND", changed.DestinationICAO)
}

// A field this dataset cannot place is not a reason to refuse a VFR pilot a
// code. The destination is not a clearance limit and nothing downstream is
// authorized by it, so the code goes out and the field is left unrecorded
// rather than recorded wrongly.
func TestAVFRDestinationThisDatasetCannotPlaceIsNotAnObstacle(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{
		"vfr": "departing", "destination_icao": "ZZZZ",
	}))

	text, clearance := issuedClearance(t, h, "VFR to ZZZZ, request squawk")
	assert.Empty(t, clearance.DestinationICAO)
	assert.Contains(t, text, "squawk")
}

// Special VFR is authority to operate in a control zone below the visual
// minima, and the control zone belongs to Tower. Answering with a squawk code
// would look to the pilot exactly like being given what they asked for.
func TestSpecialVFRIsRefusedAndSentToTower(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{"vfr": "special"}))

	result, err := h.Pilot(context.Background(), "request special VFR out of the zone")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, special VFR, contact Tower one one eight point eight.",
		result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance, "no code, and nothing issued")
}

// A field with no published Tower gets the refusal without a channel rather
// than a channel that does not exist.
func TestSpecialVFRAtAFieldWithNoTowerIsStillRefused(t *testing.T) {
	model := &speaking{turns: []judgementStub{vfrRequest(map[string]string{"vfr": "special"})}}
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "request special VFR")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, special VFR is not Delivery's to give.",
		result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// Giving up an IFR clearance to go VFR is the end of one thing and the start of
// another. It used to be absorbed into an "amended clearance" that said nothing
// about the clearance the pilot had just given back.
func TestGoingVFRAfterAnIFRClearanceIsACancellation(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, ifr := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	h.Advance(time.Minute)
	model.turns = append(model.turns, vfrRequest(map[string]string{"vfr": "departing"}))
	text, vfr := issuedClearance(t, h, "cancel IFR, we will go VFR")

	assert.Contains(t, text, "cancellation received")
	assert.NotContains(t, text, "amended clearance",
		"they are not being given a changed version of what they had")
	assert.Equal(t, delivery.RulesVFR, vfr.Rules)
	assert.False(t, vfr.Amended)
	assert.NotEqual(t, ifr.ID, vfr.ID)
}

// And the reverse: a VFR flight that decides to go IFR was never holding a
// clearance, so nothing is cancelled and nothing is amended.
func TestGoingIFRAfterAVFRCodeIsNotAnAmendment(t *testing.T) {
	h, model := flyingVFR(t, vfrRequest(map[string]string{"vfr": "departing"}))
	_, code := issuedClearance(t, h, "VFR to the north, request squawk")

	h.Advance(time.Minute)
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	})
	text, ifr := issuedClearance(t, h, "actually we would like IFR to CYYZ, flight level two three zero")

	assert.Equal(t, delivery.RulesIFR, ifr.Rules)
	assert.False(t, ifr.Amended)
	assert.Contains(t, text, "cleared to Toronto")
	assert.Equal(t, code.Squawk, ifr.Squawk, "the code was already theirs")
}

// The strip a later position reads says which kind of VFR flight this is.
func TestTheBoardCarriesWhatKindOfVFRFlightThisIs(t *testing.T) {
	record := newBoard()
	model := &speaking{turns: []judgementStub{vfrRequest(map[string]string{"vfr": "local"})}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(), Strips: record,
	})
	_, clearance := issuedClearance(t, h, "request squawk, staying in the circuit")

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	strip, held := record.standing(t)
	require.True(t, held)
	assert.Equal(t, "local", strip.VFR)
	assert.False(t, strip.IFR)
	assert.False(t, strip.Cleared())
}
