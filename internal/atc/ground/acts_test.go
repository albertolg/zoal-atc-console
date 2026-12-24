package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestGroundAnswersAnEmergencyHiddenBehindATaxiRequestFirst(t *testing.T) {
	h := complexGround(t, saying(
		judgementStub{Intent: "taxi_request", Confidence: 0.96,
			Slots: map[string]string{"destination": "runway 07"}},
		judgementStub{Intent: "distress", Confidence: 0.94,
			Slots: map[string]string{"problem": "smoke in the cockpit"}},
	))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(),
		"Test one two three, ready to taxi, and we have smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Nil(t, groundState(t, h).Taxi, "the routine request behind the emergency was acted on")
	assert.Equal(t, []string{"taxi_request"}, groundState(t, h).AlsoHeard)
	require.Len(t, groundState(t, h).DeferredActs, 1)
	assert.Equal(t, "runway 07", groundState(t, h).DeferredActs[0].Slots["destination"],
		"the grounded detail behind the deferred act must not disappear")
}

func TestGroundOwnsCompoundActPriorityRatherThanTheModel(t *testing.T) {
	h := complexGround(t, saying(
		judgementStub{Intent: "contact", Confidence: 0.95},
		judgementStub{Intent: "radio_check", Confidence: 0.94},
		judgementStub{Intent: "urgency", Confidence: 0.93,
			Slots: map[string]string{"problem": "minimum fuel"}},
	))

	result, err := h.Pilot(context.Background(), "Ground, radio check, and minimum fuel")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Equal(t, []string{"radio_check", "contact"}, groundState(t, h).AlsoHeard)
}

func TestGroundRefusesMoreThanThreeActs(t *testing.T) {
	h := complexGround(t, saying(
		judgementStub{Intent: "contact", Confidence: 0.9},
		judgementStub{Intent: "radio_check", Confidence: 0.9},
		judgementStub{Intent: "taxi_request", Confidence: 0.9},
		judgementStub{Intent: "readback", Confidence: 0.9},
	))

	result, err := h.Pilot(context.Background(), "several transmissions ran together")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Equal(t, "unknown", groundState(t, h).LastIntent)
}
