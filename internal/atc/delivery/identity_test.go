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

// In the session that started this hardening pass the pilot called themselves
// AC21 on every transmission and the flight fact said N050SB. Every clearance
// went out addressed to a name the pilot had never used, and nothing noticed.

// flying is a controller working one aircraft the console knows by name.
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

// The live case. A clearance to somebody who has never used the name it is
// addressed to is a clearance issued to nobody.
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

// Asking is not adopting. A controller that reads the claimed callsign back has
// told the pilot their name was accepted.
func TestTheQuestionDoesNotRepeatTheNameTheConsoleDoesNotHold(t *testing.T) {
	h := flyingAs(t, "N050SB", requestingAs("AC21"))

	result, err := h.Pilot(context.Background(), "AC21, IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "AC21")
	assert.Contains(t, result.Transmission.Text, "N050SB")
}

// Pilots drop their callsign constantly, on everything after the first
// transmission of a conversation. Absent is not mismatched.
func TestSayingNoCallsignIsNotADisagreement(t *testing.T) {
	h := flyingAs(t, "N050SB", requestingAs(""))

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}

// How a callsign is written is not what it says.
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

// A callsign that merely contains another is a different aircraft. Two real
// ones on the same frequency is exactly the case this exists for.
func TestASimilarCallsignIsStillADifferentAircraft(t *testing.T) {
	h := flyingAs(t, "AC21", requestingAs("AC212"))

	result, err := h.Pilot(context.Background(), "AC212, IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// Somebody declaring a mayday under a name this console does not recognise is
// still somebody declaring a mayday.
func TestAnEmergencyIsAnsweredWhoeverIsCalling(t *testing.T) {
	h := flyingAs(t, "N050SB",
		judging("distress", 0.97, map[string]string{"callsign": "AC21", "problem": "smoke"}))

	result, err := h.Pilot(context.Background(), "mayday, AC21, smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.True(t, deliveryState(t, h).Emergency)
}

// A readback under the wrong name does not accept a clearance. Somebody else
// reading back your clearance is the case that makes this matter.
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

// A flight the simulator never named has nothing to compare against, and
// refusing to work them would mute a pilot rather than protect one.
func TestAFlightWithNoNameIsStillWorked(t *testing.T) {
	h := flyingAs(t, "", requestingAs("AC21"))

	result, err := h.Pilot(context.Background(), "AC21, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}

// The model cut the callsign short and filed the rest somewhere else: "delta
// alpha Lima, 114" came back as callsign "delta alpha Lima". The whole of it is
// in what the pilot said, so it is the pilot saying their own callsign.
func TestACallsignTheModelCutShortIsStillThePilots(t *testing.T) {
	h := flyingAs(t, "DAL114", requestingAs("delta alpha Lima"))
	result, err := h.Pilot(context.Background(), "Pearson delivery, delta alpha Lima, 114, IFR to CYYZ")
	require.NoError(t, err)
	_, _, refused := identityRefused(t, result)
	assert.False(t, refused)
}

// Cut short is not the same as missing. A claim that is the start of the
// callsign, with the rest nowhere in the transmission, is still asked about.
func TestTheStartOfACallsignAloneIsStillAsked(t *testing.T) {
	h := flyingAs(t, "DAL114", requestingAs("delta alpha Lima"))
	result, err := h.Pilot(context.Background(), "Pearson delivery, delta alpha Lima, IFR to CYYZ")
	require.NoError(t, err)
	_, _, refused := identityRefused(t, result)
	assert.True(t, refused)
}
