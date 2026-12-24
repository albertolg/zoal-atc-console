package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A mayday on final naming its runway is cleared to land on it at once, with
// the mayday acknowledged (#1312, FAA JO 7110.65 10-2-1a, 2-1-4). The runway
// is taken through the authority like any arrival's, so the hold is there
// before the words are said.
func TestAMaydayOnFinalIsClearedToLand(t *testing.T) {
	h, runways := ottawa(t, &speaking{turns: []judgementStub{{
		Intent: "distress", Confidence: 0.97,
		Slots: map[string]string{"problem": "engine fire", "runway": "25", "position": "final"},
	}}})
	result, err := h.World(at("fivemile25", false)).
		Pilot(context.Background(), "mayday mayday mayday, test one two three, engine fire, five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "TEST123, roger mayday, ")
	assert.Contains(t, result.Transmission.Text, "cleared to land")
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held, "the runway is held before the clearance is spoken")

	state := towerState(t, h)
	require.NotNil(t, state.Emergency)
	assert.True(t, state.Emergency.Distress)
	assert.Equal(t, "engine fire", state.Emergency.Problem)
}

// An arrival already cleared to land that declares an emergency hears its
// clearance again with the emergency acknowledged: the runway it has stands.
func TestAMaydayAfterTheLandingClearanceKeepsIt(t *testing.T) {
	h, runways, _ := clearedToLand(t, judgementStub{
		Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "smoke in the cockpit"},
	})
	result, err := h.World(at("shortfinal25", false)).
		Pilot(context.Background(), "mayday mayday, test one two three, smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "TEST123, roger mayday, ")
	assert.Contains(t, result.Transmission.Text, "cleared to land")
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
}

// An emergency with no runway to act on asks for what is missing, and a
// pan-pan that did not say what is wrong is asked the nature too.
func TestAPanPanWithNothingToActOnIsAskedTheNature(t *testing.T) {
	h, _ := ottawa(t, &speaking{turns: []judgementStub{{Intent: "urgency", Confidence: 0.94}}})
	result, err := h.World(at("fivemile25", false)).
		Pilot(context.Background(), "pan pan pan pan, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger pan pan, say nature of emergency and intentions.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	state := towerState(t, h)
	require.NotNil(t, state.Emergency)
	assert.False(t, state.Emergency.Distress)
}

// Distress once declared is not downgraded by a later pan-pan.
func TestDistressIsNotDowngraded(t *testing.T) {
	h, _ := ottawa(t, &speaking{turns: []judgementStub{
		{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
		{Intent: "urgency", Confidence: 0.9},
	}})
	h.World(at("fivemile25", false))
	_, err := h.Pilot(context.Background(), "mayday, test one two three, engine failure")
	require.NoError(t, err)
	result, err := h.Pilot(context.Background(), "pan pan, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", result.Transmission.Text)
	assert.True(t, towerState(t, h).Emergency.Distress)
}

// A mayday said behind a readback is the mayday.
func TestAMaydayBehindAReadbackIsTheMayday(t *testing.T) {
	h, _, _ := clearedToLand(t, judgementStub{
		Intent: "readback", Confidence: 0.9, Slots: map[string]string{"runway": "25"},
		Also: []judgementStub{{Intent: "distress", Confidence: 0.95, Slots: map[string]string{"problem": "engine fire"}}},
	})
	result, err := h.World(at("shortfinal25", false)).
		Pilot(context.Background(), "cleared to land two five, mayday, engine fire")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger mayday")
	assert.Equal(t, []string{"readback"}, towerState(t, h).AlsoHeard)
}
