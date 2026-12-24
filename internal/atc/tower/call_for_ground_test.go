package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// groundOnThisChannel is a field whose tower works ground control on its own
// channel, as Tuxtla's does on 118.6.
func groundOnThisChannel(t *testing.T) {
	t.Helper()
	saved := positions["CYOW"]
	t.Cleanup(func() { positions["CYOW"] = saved })
	positions["CYOW"] = []contract.StationView{
		{ID: "CYOW_TWR_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: towerChannel, CombinedWith: contract.RoleTower},
		{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 128175000},
	}
}

// landedAndHandedOver is an arrival off the runway and sent to Ground.
func landedAndHandedOver(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	h, _, _ := clearedToLand(t, next...)
	result, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Equal(t, "ground", towerState(t, h).HandedTo)
	return h
}

// Into Tuxtla on 16 December N508SB was told "remain this frequency", asked to
// taxi to gate 5 fifty seconds later, and was answered by nobody: the call came
// back to Tower, which took it for a goodbye (T58, #1460). Ground is given the
// words and answers them.
func TestATaxiRequestAfterLandingIsGivenToGroundOnASharedChannel(t *testing.T) {
	remark := judgementStub{Intent: "off_procedure", Confidence: 0.9, Slots: map[string]string{}}
	for name, heard := range map[string]judgementStub{
		"no act here for it":           remark,
		"taken for an opening call":    {Intent: "contact", Confidence: 0.9},
		"in doubt":                     {Intent: "off_procedure", Confidence: 0.2},
		"behind a readback":            {Intent: "readback", Confidence: 0.9, Also: []judgementStub{remark}},
		"behind a report of being off": {Intent: "runway_vacated", Confidence: 0.9, Also: []judgementStub{remark}},
	} {
		t.Run(name, func(t *testing.T) {
			groundOnThisChannel(t)
			h := landedAndHandedOver(t, heard)
			result, err := h.Pilot(context.Background(), "test one two three, request taxi to gate 5")
			require.NoError(t, err)
			assert.Nil(t, result.Transmission, "Ground answers, and only Ground")
			assert.Equal(t, "tower_call_given_to_ground", result.NoActionReason)
			effect := coordinated(t, result.Coordination, "tower.call_for_ground")
			assert.Equal(t, contract.RoleGround, effect.To)
			var call struct {
				Text    string `json:"text"`
				Ordinal uint64 `json:"ordinal"`
			}
			require.NoError(t, json.Unmarshal(effect.Payload, &call))
			assert.Equal(t, "test one two three, request taxi to gate 5", call.Text)
			assert.NotZero(t, call.Ordinal)
		})
	}
}

// Said in one breath, before this position had sent the aircraft anywhere.
func TestClearOfTheRunwayAndTheTaxiInOneCallIsAnsweredOnce(t *testing.T) {
	both := judgementStub{Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{},
		Also: []judgementStub{{Intent: "off_procedure", Confidence: 0.9, Slots: map[string]string{}}}}

	groundOnThisChannel(t)
	h, runways, _ := clearedToLand(t, both)
	result, err := h.World(at("taxiwayclear", true)).Pilot(context.Background(), "clear of two five, request taxi to gate 5")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	coordinated(t, result.Coordination, "tower.handoff")
	coordinated(t, result.Coordination, "tower.call_for_ground")
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is given back all the same")
}

// A readback and a goodbye are this position's own, and Ground on a channel of
// its own is called there.
func TestWhatIsNotGroundsToAnswerIsNotGivenToIt(t *testing.T) {
	t.Run("a readback", func(t *testing.T) {
		groundOnThisChannel(t)
		h := landedAndHandedOver(t, judgementStub{Intent: "readback", Confidence: 0.9})
		result, err := h.Pilot(context.Background(), "remain this frequency, test one two three")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission)
		assert.Empty(t, result.Coordination)
	})
	t.Run("a mayday", func(t *testing.T) {
		groundOnThisChannel(t)
		h := landedAndHandedOver(t, judgementStub{Intent: "distress", Confidence: 0.95})
		result, err := h.Pilot(context.Background(), "mayday mayday mayday, engine fire")
		require.NoError(t, err)
		assert.NotNil(t, result.Transmission)
	})
	t.Run("Ground on its own channel", func(t *testing.T) {
		h := landedAndHandedOver(t, judgementStub{Intent: "off_procedure", Confidence: 0.9})
		result, err := h.Pilot(context.Background(), "good day, test one two three")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission)
		assert.Empty(t, result.Coordination)
		assert.Equal(t, "tower_handed_on", result.NoActionReason)
	})
}
