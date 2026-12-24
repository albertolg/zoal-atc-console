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

// How well the console heard is a different doubt from how sure the model is
// about what it read, and only one of them was ever checked.
//
// The numbers below are not invented. The only two transmissions this console
// has transcribed from real radio scored 0.823 and 0.817, and the second is the
// one that came back with "as well" for "as filed" and "squat" for squawk.

// mumbled is a transmission the transcriber was not sure of. The harness speaks
// with certainty by default, which is what a typed turn is and what no radio is.
func mumbled(t *testing.T, h *scenario.Harness, text string, confidence float64) atcruntime.Result {
	t.Helper()
	result, err := h.Heard(confidence).Pilot(context.Background(), text)
	require.NoError(t, err)
	return result
}

func refusedForCapture(t *testing.T, result atcruntime.Result) (float64, bool) {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.poorly_heard" {
			continue
		}
		var payload struct {
			Confidence float64 `json:"confidence"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Confidence, true
	}
	return 0, false
}

// A model certain about words the transcriber was not certain of used to
// produce a clearance like any other.
func TestAClearanceIsNotIssuedFromAudioNobodyCouldRead(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.98,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result := mumbled(t, h, "...eye eff arr ... yankee ... two three ...", 0.2)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "unreadable",
		"a pilot told only to say again repeats words that were understood")
	assert.Nil(t, deliveryState(t, h).Clearance)

	confidence, refused := refusedForCapture(t, result)
	require.True(t, refused, "the refusal has to leave a record of why")
	assert.InDelta(t, 0.2, confidence, 0.001)
}

// The threshold is set below what this console has actually received. A gate
// that refuses every real pilot is not a safety measure.
func TestTheGateDoesNotRefuseTheTransmissionsThisConsoleHasHad(t *testing.T) {
	for _, confidence := range []float64{0.8232, 0.8173} {
		h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
			Model: judging("clearance_request", 0.95,
				map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
			Airports: airports(), Stations: stations(),
			Weather: reporting(observedAt), Plans: nothingFiled(),
		})

		result := mumbled(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero", confidence)
		require.NotNil(t, result.Transmission)
		assert.Equal(t, contract.CategoryClearance, result.Transmission.Category,
			"a real transmission at %.4f was refused", confidence)
	}
}

// A readback is authority too. Accepting one from audio nobody could read is
// how a clearance comes to be believed accepted when nothing was heard.
func TestAReadbackIsNotAcceptedFromAudioNobodyCouldRead(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")

	model.turns = append(model.turns, correctReadback(clearance))
	result := mumbled(t, h, "...cleared ... squawk ...", 0.3)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.False(t, deliveryState(t, h).Clearance.ReadBack,
		"a clearance was believed accepted from audio nobody could read")
}

// Refusing to hear a mayday because the audio was poor is the worst trade
// available. Acknowledging one that was not said costs a transmission.
func TestAnEmergencyIsHeardHoweverBadlyItArrived(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("distress", 0.9, map[string]string{"problem": "fire"}),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result := mumbled(t, h, "...ayday... ire...", 0.15)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.True(t, deliveryState(t, h).Emergency)
}

// A pilot whose audio is poor is exactly who is asking for a radio check, and
// exactly who must not be refused one.
func TestARadioCheckIsAnsweredHoweverBadlyItArrived(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("radio_check", 0.9, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result := mumbled(t, h, "...adio check...", 0.2)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "unreadable",
		"the answer to a radio check is what was actually heard")
}

// Five was being said on every radio check, from nothing but the model having
// classified the words as one. The scale runs one to five and this console has
// no instrument for any of them.
func TestAReadableRadioCheckDoesNotInventANumber(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("radio_check", 0.95, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "delivery, test one two three, how do you read")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "you are readable")
	assert.NotContains(t, result.Transmission.Text, "five")
}

// A typed transmission is certain by construction: those are the pilot's own
// characters, and nothing transcribed them.
func TestATypedTurnIsNeverRefusedForCapture(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}
