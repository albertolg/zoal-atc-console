package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestGroundAnswersMaydayAndRecordsItsNature(t *testing.T) {
	h := complexGround(t, judging("distress", 0.98, map[string]string{
		"callsign": "AC21", "problem": "brake fire",
	}))
	h.Flight(contract.FlightView{
		ID: "flight-1", Callsign: "N050SB", ActiveFrequencyHz: groundChannel,
	})

	result, err := h.Pilot(context.Background(), "mayday, AC21, brake fire")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "roger mayday")
	assert.Contains(t, result.Transmission.Text, "say intentions")
	assert.False(t, result.Transmission.RequiresReadback)
	state := groundState(t, h)
	assert.True(t, state.Emergency)
	assert.Equal(t, "distress", state.EmergencyKind)
	assert.Equal(t, "brake fire", state.EmergencyProblem)
}

func TestGroundKeepsPanPanDistinctFromMayday(t *testing.T) {
	h := complexGround(t, judging("urgency", 0.96,
		map[string]string{"problem": "sick passenger"}))

	result, err := h.Pilot(context.Background(), "pan pan, sick passenger")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger pan pan")
	assert.NotContains(t, result.Transmission.Text, "mayday")
	assert.Equal(t, "urgency", groundState(t, h).EmergencyKind)
}

// An emergency cancels the wait for Tower to take the aircraft.
//
// The aeroplane is not going across a runway now, and an acceptance that
// arrives afterwards is answering an offer this position has stopped making.
func TestAnEmergencyStopsTheAircraftGoingToTowerToCross(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"problem": "smoke"}},
	}}
	h := complexGround(t, model)
	h.World(at("hold14"))

	_, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	declared, err := h.Pilot(context.Background(), "mayday, smoke")
	require.NoError(t, err)
	require.NotNil(t, declared.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, declared.Transmission.Category)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nobody is sent anywhere mid-emergency")
	assert.Empty(t, groundState(t, h).AwayAtTower)
}
