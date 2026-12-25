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

// What a VFR pilot asked for and what is recorded about it, so that a later,
// different request is not taken for a repeat.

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

// A pilot leaving the area is given the departure frequency.
func TestADepartingVFRFlightIsRecordedAndSentToDeparture(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{"vfr": "departing"}))

	text, clearance := issuedClearance(t, h, "VFR to the north, request squawk")
	assert.Equal(t, delivery.VFRDeparting, clearance.VFR)
	assert.Contains(t, text, "departure frequency one two eight point one seven five")
}

// An aircraft staying in the circuit never calls Departure, so no departure
// frequency is given.
func TestALocalVFRFlightIsNotSentToDeparture(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{"vfr": "local"}))

	text, clearance := issuedClearance(t, h, "request squawk, staying in the circuit")
	assert.Equal(t, delivery.VFRLocal, clearance.VFR)
	assert.NotContains(t, text, "departure frequency")
	assert.Contains(t, text, "squawk", "they still get a code and the altimeter")
	assert.Zero(t, clearance.DepartureFrequencyHz)
}

// A pilot who did not say whether they are staying or leaving is given the
// frequency.
func TestAVFRRequestThatSaysNeitherStillGetsTheOrdinaryAnswer(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(nil))

	text, clearance := issuedClearance(t, h, "request VFR squawk")
	assert.Empty(t, string(clearance.VFR))
	assert.Contains(t, text, "departure frequency")
}

// A pilot who was flying circuits and now wants to leave is making a new
// request.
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

// The same request twice is a repeat, and gets the same code.
func TestTheSameVFRRequestTwiceIsStillARepeat(t *testing.T) {
	h, model := flyingVFR(t, vfrRequest(map[string]string{"vfr": "local"}))
	_, first := issuedClearance(t, h, "request squawk, staying in the circuit")

	h.Advance(time.Minute)
	model.turns = append(model.turns, vfrRequest(map[string]string{"vfr": "local"}))
	_, again := issuedClearance(t, h, "say again our squawk")

	assert.Equal(t, first.ID, again.ID)
	assert.Equal(t, first.Squawk, again.Squawk)
}

// The strip records where a VFR flight is going. This is not a clearance limit,
// since a VFR flight is not cleared anywhere.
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

// A VFR destination authorizes nothing, so one the dataset cannot place does
// not stop the code from being issued. The destination is left unrecorded.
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
// would look like approval.
func TestSpecialVFRIsRefusedAndSentToTower(t *testing.T) {
	h, _ := flyingVFR(t, vfrRequest(map[string]string{"vfr": "special"}))

	result, err := h.Pilot(context.Background(), "request special VFR out of the zone")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, special VFR, contact Tower one one eight point eight.",
		result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance, "no code, and nothing issued")
}

// A field with no published Tower gives the refusal without a channel.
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

// Going VFR while holding an IFR clearance cancels that clearance, and the
// reply says so rather than calling it an amendment.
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

// A VFR flight holds no clearance, so going IFR cancels nothing and amends
// nothing.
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
