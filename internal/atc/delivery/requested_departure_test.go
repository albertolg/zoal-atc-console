package delivery_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A pilot asking for a departure procedure (D66).
//
// San Francisco, 16 November 2026: ACL1 filed SFO5, was cleared on the SAHEY
// four because SFO5 is not published off the runway in use, asked for SFO5,
// and was told "unable, contact Ground". These are that flight's facts at a
// fixture field: SFO5 a radar-vector departure off 01 and 28, SAHEY4 and
// SSTIK5 climb-via departures off 10 and 01 respectively.

func sfo5() contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "SFO5",
		Runways: []string{"01L", "01R", "28L", "28R"}, RadarVectored: true,
	}
}

func sahey4() contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "SAHEY4",
		Runways:     []string{"10L", "10R", "19L", "19R"},
		Transitions: []string{"KAYEX", "KTINA", "NTELL", "SUSEY"},
	}
}

func sstik5() contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "SSTIK5",
		Runways:     []string{"01L", "01R"},
		Transitions: []string{"KAYEX", "OAK"},
	}
}

func wesla5() contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: "WESLA5",
		Runways:     []string{"01L", "01R"},
		Transitions: []string{"YYUNG"},
	}
}

// tahoe is the plan ACL1 filed, at the fixture field.
func tahoe(route string) contract.FlightPlan {
	return contract.FlightPlan{
		Origin: "CYYZ", Destination: "CYUL", CruiseAltitudeFt: 17000, Route: route,
	}
}

// departingOn is a US Delivery with the given runway in use and procedures
// published, hearing the pilot say each of turns in order.
func departingOn(t *testing.T, runway string, procedures []contract.Procedure,
	plan contract.FlightPlan, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	fields, inUse := departingUnder(t, "USA United States", runway, procedures)
	return working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: &speaking{turns: turns}, Airports: fields, Stations: stations(),
		Plans: filed(plan), Field: inUse,
	})
}

func asksForClearance() judgementStub {
	return judgementStub{Intent: "clearance_request", Confidence: 0.95}
}

func asksForDeparture(slots map[string]string) judgementStub {
	return judgementStub{Intent: "departure_request", Confidence: 0.94, Slots: slots}
}

func say(t *testing.T, h *scenario.Harness, words string) string {
	t.Helper()
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "%q was answered with nothing", words)
	return result.Transmission.Text
}

// departureRefusal is why the controller said no, read from its own record.
func departureRefusal(t *testing.T, h *scenario.Harness, words string) (string, string) {
	t.Helper()
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	for _, event := range result.Events {
		if event.Kind != "delivery.departure_requested" {
			continue
		}
		var payload struct {
			Refused string `json:"refused"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Refused, result.Transmission.Text
	}
	t.Fatalf("%q recorded no departure request", words)
	return "", ""
}

// A SID is never "as filed" under the FAA order. 4-3-3: "(SID name and
// number) departure, (transition) transition; then, as filed".
func TestAnFAAClearanceSaysThenAsFiledAfterTheDeparture(t *testing.T) {
	h := departingOn(t, "10L", []contract.Procedure{sfo5(), sahey4()},
		tahoe("SFO5 OAK V6 SWR DCT"), asksForClearance())

	text, clearance := issuedClearance(t, h, "request IFR clearance")

	assert.Equal(t, "SAHEY4", clearance.Departure,
		"SFO5 is not published off the runway in use, so it is not the one assigned")
	assert.Contains(t, text, "SAHEY four departure, then as filed")
	assert.NotContains(t, text, "SAHEY four departure as filed",
		"that reads as though SAHEY4 were what was filed")
}

// The live flight. Off 10L the SFO5 cannot be flown, and the answer is
// "unable" with the reason, not "contact Ground".
func TestADepartureNotPublishedOffTheRunwayInUseIsRefusedWithTheReason(t *testing.T) {
	h := departingOn(t, "10L", []contract.Procedure{sfo5(), sahey4()},
		tahoe("SFO5 OAK V6 SWR DCT"),
		asksForClearance(), asksForDeparture(map[string]string{"departure": "SFO5"}))
	_, issued := issuedClearance(t, h, "request IFR clearance")

	refusal, text := departureRefusal(t, h, "request SFO5 departure")

	assert.Equal(t, "not_off_runway_in_use", refusal)
	assert.Contains(t, text, "unable SFO five departure, departures are using runway one zero left")
	assert.Contains(t, text, "your clearance is unchanged")
	assert.NotContains(t, text, "contact Ground")
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, issued.ID, state.Clearance.ID, "a refusal leaves the clearance in force alone")
	assert.Equal(t, "SAHEY4", state.Clearance.Departure)
	assert.Nil(t, state.Departure, "a refused choice is not held")
}

// Granted: the clearance is reissued as an amendment on the departure the
// pilot asked for, and the pilot's choice is held.
func TestARequestedDepartureIsGrantedAsAnAmendedClearance(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		asksForClearance(), asksForDeparture(map[string]string{"departure": "the SFO five departure"}))
	_, first := issuedClearance(t, h, "request IFR clearance")
	require.Equal(t, "SSTIK5", first.Departure)

	text := say(t, h, "request SFO5 departure")

	assert.Contains(t, text, "amended clearance, cleared to Montreal Trudeau Intl airport, SFO five departure, then as filed")
	assert.Contains(t, text, "climb and maintain",
		"a radar-vector departure is issued with an altitude (4-3-3 6.2)")
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, "SFO5", state.Clearance.Departure)
	assert.True(t, state.Clearance.Amended)
	assert.Equal(t, first.Squawk, state.Clearance.Squawk, "the code is the aircraft's, not the clearance's")
	require.NotNil(t, state.Departure)
	assert.Equal(t, "SFO5", state.Departure.Ident)
}

// The pilot's choice outlives the clearance it went into: asking for a
// different level afterwards is not asking to leave another way.
func TestTheChosenDepartureSurvivesALaterAmendment(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		asksForClearance(),
		asksForDeparture(map[string]string{"departure": "SFO5"}),
		judgementStub{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"altitude_ft": "15000"}})
	issuedClearance(t, h, "request IFR clearance")
	say(t, h, "request SFO5 departure")

	text := say(t, h, "request one five thousand")

	assert.Contains(t, text, "SFO five departure")
	assert.Equal(t, "SFO5", deliveryState(t, h).Clearance.Departure)
}

// The name the model wrote is resolved against what is published, and only
// the published identifier is said. One the field does not publish is "that
// departure", because the only spelling of it is the model's.
func TestADepartureThisFieldDoesNotPublishIsRefusedWithoutRepeatingTheName(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		asksForClearance(), asksForDeparture(map[string]string{"departure": "PORTE3"}))
	issuedClearance(t, h, "request IFR clearance")

	refusal, text := departureRefusal(t, h, "request the porte three")

	assert.Equal(t, "not_published", refusal)
	assert.Contains(t, text, "unable, that departure is not published here")
	assert.NotContains(t, text, "PORTE")
}

// A transcriber-bent name is still the procedure, when only one is that close.
func TestABentProcedureNameStillFindsTheOnePublishedProcedure(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("OAK V6 SWR DCT"),
		asksForDeparture(map[string]string{"departure": "sstick five"}))

	text, clearance := issuedClearance(t, h, "request the sstick five departure")

	assert.Equal(t, "SSTIK5", clearance.Departure)
	assert.Contains(t, text, "SSTIK five departure, OAK transition, then as filed")
}

// A procedure flown by its own fixes has to arrive somewhere on the route, or
// "then, as filed" starts from nowhere.
func TestADepartureThatDoesNotJoinTheFiledRouteIsRefused(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), wesla5()},
		tahoe("OAK V6 SWR DCT"),
		asksForClearance(), asksForDeparture(map[string]string{"departure": "WESLA5"}))
	issuedClearance(t, h, "request IFR clearance")

	refusal, text := departureRefusal(t, h, "request the WESLA five")

	assert.Equal(t, "does_not_join_route", refusal)
	assert.Contains(t, text, "unable WESLA five departure, it does not join your filed route")
}

// A transition the procedure does not publish is refused rather than said.
func TestATransitionTheDepartureDoesNotPublishIsRefused(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("OAK V6 SWR DCT"),
		asksForDeparture(map[string]string{"departure": "SSTIK5", "transition": "PORTE"}))

	refusal, text := departureRefusal(t, h, "request the SSTIK five, PORTE transition")

	assert.Equal(t, "transition_not_published", refusal)
	assert.Contains(t, text, "unable, that transition is not published on the SSTIK five departure")
	assert.NotContains(t, text, "your clearance is unchanged", "there is no clearance yet")
}

// Asking for the one already issued is answered with the clearance in force,
// not an amendment.
func TestAskingForTheDepartureAlreadyIssuedRepeatsTheClearance(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		asksForClearance(), asksForDeparture(map[string]string{"departure": "SSTIK5", "transition": "OAK"}))
	_, first := issuedClearance(t, h, "request IFR clearance")

	text := say(t, h, "request the SSTIK five, OAK transition")

	assert.NotContains(t, text, "amended clearance")
	assert.Contains(t, text, "SSTIK five departure")
	assert.Equal(t, first.ID, deliveryState(t, h).Clearance.ID)
}

// A clearance asked for with a departure named is issued on that departure,
// and is a first clearance rather than an amendment.
func TestAClearanceRequestNamingADepartureIsIssuedOnIt(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		judgementStub{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"departure": "SFO5"}})

	text, clearance := issuedClearance(t, h, "IFR to Montreal, request the SFO five departure")

	assert.Equal(t, "SFO5", clearance.Departure)
	assert.False(t, clearance.Amended)
	assert.NotContains(t, text, "amended clearance")
	assert.Contains(t, text, "SFO five departure, then as filed")
}

// The pilot asked for a clearance too, so a refused departure is said in front
// of the clearance they get instead.
func TestARefusedDepartureOnAClearanceRequestStillClearsTheAircraft(t *testing.T) {
	h := departingOn(t, "10L", []contract.Procedure{sfo5(), sahey4()},
		tahoe("SFO5 OAK V6 SWR DCT"),
		judgementStub{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"departure": "SFO5"}})

	refusal, text := departureRefusal(t, h, "IFR to Montreal, request the SFO five departure")

	assert.Equal(t, "not_off_runway_in_use", refusal)
	assert.Regexp(t, `^\S+, unable SFO five departure, departures are using runway one zero left\. cleared to `, text)
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, "SAHEY4", state.Clearance.Departure)
	assert.NotContains(t, state.Clearance.Text, "unable",
		"the readback is checked against the clearance, not the refusal in front of it")
}

// "No SID" is the pilot's to decide (4-3-2 c) and is never refused: the
// clearance goes out on the filed route with an altitude to maintain.
func TestNoSIDIsClearedOnTheFiledRouteWithAnAltitude(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		asksForClearance(), asksForDeparture(map[string]string{"departure": "none"}))
	issuedClearance(t, h, "request IFR clearance")

	text := say(t, h, "we'd like to go no SID")

	assert.Contains(t, text, "amended clearance, cleared to Montreal Trudeau Intl airport as filed")
	assert.Contains(t, text, "climb and maintain")
	assert.NotContains(t, text, "departure,")
	state := deliveryState(t, h)
	assert.Empty(t, state.Clearance.Departure)
	assert.Equal(t, "pilot_asked_for_no_sid", state.Clearance.DepartureNone)
}

// "Unable" naming the SID asks what they want instead.
func TestUnableTheDepartureAsksWhichDepartureTheyWant(t *testing.T) {
	h := departingOn(t, "01L", []contract.Procedure{sfo5(), sstik5()},
		tahoe("SSTIK5 OAK V6 SWR DCT"),
		asksForClearance(),
		judgementStub{Intent: "unable", Confidence: 0.94, Slots: map[string]string{"element": "departure"}})
	issuedClearance(t, h, "request IFR clearance")

	text := say(t, h, "unable the SSTIK five")

	assert.Contains(t, text, "say the departure you are requesting, or advise no SID")
}
