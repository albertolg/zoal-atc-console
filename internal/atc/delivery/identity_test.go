package delivery_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A callsign heard on the radio is compared with the one the flight is known
// by, so a clearance is not addressed to a name the pilot has never used.

// flyingAs is a controller working one aircraft the console knows by name.
func flyingAs(t *testing.T, callsign string, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	h.Flight(contract.FlightView{
		ID: "flight-1", Callsign: callsign, ActiveFrequencyHz: deliveryChannel,
	})
	return h
}

func requestingAs(claimed string) contract.LanguageModel {
	slots := map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}
	if claimed != "" {
		slots["callsign"] = claimed
	}
	return judging("clearance_request", 0.95, slots)
}

func identityRefused(t *testing.T, result atcruntime.Result) (string, string, bool) {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.identity_unsettled" {
			continue
		}
		var payload struct {
			Claimed string `json:"claimed"`
			Known   string `json:"known"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Claimed, payload.Known, true
	}
	return "", "", false
}

// No clearance is issued while the two callsigns disagree.
func TestAClearanceIsNotIssuedWhileTheVoiceAndTheFlightDisagree(t *testing.T) {
	h := flyingAs(t, "N050SB", requestingAs("AC21"))

	result, err := h.Pilot(context.Background(), "Toronto delivery AC21 requests IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "verify callsign")
	assert.Nil(t, deliveryState(t, h).Clearance)

	claimed, known, refused := identityRefused(t, result)
	require.True(t, refused)
	assert.Equal(t, "AC21", claimed)
	assert.Equal(t, "N050SB", known)
}

// Reading the claimed callsign back would tell the pilot it had been accepted.
func TestTheQuestionDoesNotRepeatTheNameTheConsoleDoesNotHold(t *testing.T) {
	h := flyingAs(t, "N050SB", requestingAs("AC21"))

	result, err := h.Pilot(context.Background(), "AC21, IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "AC21")
	assert.Contains(t, result.Transmission.Text, "N050SB")
}

// Pilots often drop their callsign after the first transmission. Absent is not
// mismatched.
func TestSayingNoCallsignIsNotADisagreement(t *testing.T) {
	h := flyingAs(t, "N050SB", requestingAs(""))

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}

// Spacing, hyphens and case do not change a callsign.
func TestSpellingAndSpacingDoNotMakeOneAircraftIntoTwo(t *testing.T) {
	for _, claimed := range []string{"AC21", "AC 21", "ac-21", "Ac21"} {
		h := flyingAs(t, "AC21", requestingAs(claimed))

		result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Equal(t, contract.CategoryClearance, result.Transmission.Category,
			"%q was treated as a different aircraft from AC21", claimed)
	}
}

// A callsign that merely contains another is a different aircraft, and both may
// be on the frequency.
func TestASimilarCallsignIsStillADifferentAircraft(t *testing.T) {
	h := flyingAs(t, "AC21", requestingAs("AC212"))

	result, err := h.Pilot(context.Background(), "AC212, IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// An emergency is answered even under a callsign this console does not
// recognise.
func TestAnEmergencyIsAnsweredWhoeverIsCalling(t *testing.T) {
	h := flyingAs(t, "N050SB",
		judging("distress", 0.97, map[string]string{"callsign": "AC21", "problem": "smoke"}))

	result, err := h.Pilot(context.Background(), "mayday, AC21, smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.True(t, deliveryState(t, h).Emergency)
}

// A readback under another callsign does not accept the clearance.
func TestAReadbackUnderAnotherNameDoesNotAcceptTheClearance(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}}
	h := flyingAs(t, "N050SB", model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	wrong := correctReadback(clearance)
	wrong.Slots["callsign"] = "AC21"
	model.turns = append(model.turns, wrong)

	result, err := h.Pilot(context.Background(), "cleared as filed, squawk "+clearance.Squawk+", AC21")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.False(t, deliveryState(t, h).Clearance.ReadBack,
		"a clearance was accepted by an aircraft that is not the one holding it")
}

// A flight the simulator never named has nothing to compare against, and is
// still worked.
func TestAFlightWithNoNameIsStillWorked(t *testing.T) {
	h := flyingAs(t, "", requestingAs("AC21"))

	result, err := h.Pilot(context.Background(), "AC21, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}

// The model may extract only the start of a callsign. When the whole of it is
// in what the pilot said, it is the pilot's own.
func TestACallsignTheModelCutShortIsStillThePilots(t *testing.T) {
	h := flyingAs(t, "DAL114", requestingAs("delta alpha Lima"))
	result, err := h.Pilot(context.Background(), "Pearson delivery, delta alpha Lima, 114, IFR to CYYZ")
	require.NoError(t, err)
	_, _, refused := identityRefused(t, result)
	assert.False(t, refused)
}

// When the rest of the callsign is nowhere in the transmission, the pilot is
// still asked.
func TestTheStartOfACallsignAloneIsStillAsked(t *testing.T) {
	h := flyingAs(t, "DAL114", requestingAs("delta alpha Lima"))
	result, err := h.Pilot(context.Background(), "Pearson delivery, delta alpha Lima, IFR to CYYZ")
	require.NoError(t, err)
	_, _, refused := identityRefused(t, result)
	assert.True(t, refused)
}
