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
)

// An emergency can be declared at the gate, and whichever controller the pilot
// is talking to has to answer it.

func declaring(problem string) contract.LanguageModel {
	return judging("distress", 0.97, map[string]string{"problem": problem})
}

func emergencyRecorded(t *testing.T, result atcruntime.Result) (bool, string, bool) {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.emergency_declared" {
			continue
		}
		var payload struct {
			Distress bool   `json:"distress"`
			Problem  string `json:"problem"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Distress, payload.Problem, true
	}
	return false, "", false
}

func TestAMaydayIsAnsweredRatherThanMisheard(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: declaring("smoke in the cockpit"), Airports: airports(),
		Stations: stations(), Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(),
		"mayday mayday mayday, test one two three, smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "roger mayday")
	assert.Contains(t, result.Transmission.Text, "say intentions",
		"7110.65 10-2-1 wants the pilot's intentions, and the rest it already has")

	distress, problem, found := emergencyRecorded(t, result)
	require.True(t, found)
	assert.True(t, distress)
	assert.Equal(t, "smoke in the cockpit", problem)
	assert.True(t, deliveryState(t, h).Emergency)
}

// Pan-Pan is urgency, not distress, and only distress has the right of way over
// all other air traffic.
func TestAPanPanIsAnsweredAsUrgencyRatherThanDistress(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("urgency", 0.95, map[string]string{"problem": "sick passenger"}),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "pan pan, test one two three, sick passenger")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger pan pan")
	assert.NotContains(t, result.Transmission.Text, "mayday")

	distress, _, found := emergencyRecorded(t, result)
	require.True(t, found)
	assert.False(t, distress)
}

// An emergency withdraws a clearance not yet read back, so the pilot is not
// chased for a readback.
func TestAnEmergencyWithdrawsAClearanceNobodyHasAccepted(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}},
		{Intent: "distress", Confidence: 0.97, Slots: map[string]string{"problem": "engine fire"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NotEmpty(t, clearance.ID)

	result, err := h.Pilot(context.Background(), "mayday, engine fire, we are stopping")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Nil(t, deliveryState(t, h).Clearance,
		"a clearance nobody accepted does not survive the aircraft declaring")
}

// A clearance the pilot already read back stands.
func TestAnEmergencyLeavesAnAcceptedClearanceAlone(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	model.turns = append(model.turns, correctReadback(clearance))
	_, err := h.Pilot(context.Background(), "cleared as filed, flight level two three zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.True(t, deliveryState(t, h).Clearance.ReadBack)

	model.turns = append(model.turns,
		judgementStub{Intent: "distress", Confidence: 0.97, Slots: map[string]string{"problem": "smoke"}})
	_, err = h.Pilot(context.Background(), "mayday, smoke")
	require.NoError(t, err)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, clearance.ID, state.Clearance.ID)
	assert.True(t, state.Emergency)
}

// An emergency does not need the word "mayday": 7110.65 10-1-1 c says to handle
// a situation believed to be one as one. The model makes that judgement.
func TestSmokeWithoutTheWordMaydayIsStillAnEmergency(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: declaring("smoke in the cabin"), Airports: airports(),
		Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(),
		"test one two three, we have smoke in the cabin, we are evacuating")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
}

// The answer to an emergency is not an instruction, so it needs no readback.
func TestAnEmergencyAnswerAsksForNoReadback(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: declaring("engine failure"), Airports: airports(),
		Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "mayday, engine failure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.False(t, result.Transmission.RequiresReadback)
}
