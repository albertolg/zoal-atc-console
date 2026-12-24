package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Into Seattle on 17 November, N225SB was told "expect visual approach runway
// one six center", asked for a vector, and was given "vectors ILS runway one
// six center approach": the approach changed without a word. Before that,
// "which approach are we expecting?" was answered "say landing runway" by a
// position that had not yet said radar contact (A52). These are those turns at
// the fixture field, in the United States and in visual conditions.

// usField is the vectoring fixture's field as a US field, which is what makes
// its arrivals expect the visual (visual_expected.go).
func usField(procedures ...contract.Procedure) contract.Airport {
	field := cyow
	field.Country = "USA United States"
	field.Procedures = procedures
	return field
}

// atAUSField is an Approach position working that field in visual conditions,
// landing 08R, with the aircraft placed but not yet heard from.
func atAUSField(t *testing.T, model contract.LanguageModel, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h := working(t, at08R(model, usField(ils08R), threshold08R))
	h.World(world)
	return h
}

func pilotSays(t *testing.T, h *scenario.Harness, words string) string {
	t.Helper()
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "%q was answered with nothing", words)
	return result.Transmission.Text
}

// The first call asking which approach to expect is the check-in, and the
// identification is the answer (4-7-10).
func TestAFirstCallAskingWhichApproachIsIdentifiedWithTheApproachToExpect(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "approach_request", Confidence: 0.92},
	}}, relativeTo(-30, 4, 250, 9000))

	text := pilotSays(t, h, "approach, which approach are we expecting?")

	assert.Contains(t, text, "radar contact")
	assert.Contains(t, text, "visual approach runway zero eight right")
	assert.NotContains(t, text, "say landing runway")
	assert.True(t, approachState(t, h).Identified)
}

// Identified, and asking: told, not asked, and nothing is started.
func TestAskingWhichApproachIsAnsweredWithTheApproachToExpect(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.92},
	}}, relativeTo(-30, 4, 250, 9000))
	pilotSays(t, h, "approach, test one two three with you")

	text := pilotSays(t, h, "which approach are we expecting?")

	assert.Equal(t, "TEST123, expect visual approach runway zero eight right.", text)
	assert.Nil(t, approachState(t, h).Vectoring, "a question about the approach starts no vectors")
}

// Asked for vectors while expecting the visual: vectors for the visual
// (7-4-2), not for the ILS the final is drawn from.
func TestVectorsAskedForWhileExpectingTheVisualAreForTheVisual(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.93, Slots: map[string]string{"runway": "08R"}},
	}}, relativeTo(-10, 4, 250, 8000))
	pilotSays(t, h, "approach, test one two three with you")

	text := pilotSays(t, h, "request vectors for runway zero eight right")

	assert.Contains(t, text, "vector for visual approach runway zero eight right")
	assert.NotContains(t, text, "ILS")
	vectoring := approachState(t, h).Vectoring
	require.NotNil(t, vectoring)
	assert.Equal(t, "I08R", vectoring.Ident,
		"the final is still the instrument approach's, for a pilot who never sees the field")
}

// The ILS asked for by name is the ILS, whatever the weather.
func TestTheILSAskedForByNameIsVectoredForTheILS(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
	}}, relativeTo(-10, 4, 250, 8000))
	pilotSays(t, h, "approach, test one two three with you")

	text := pilotSays(t, h, "request the ILS runway zero eight right")

	assert.Contains(t, text, "vectors ILS runway zero eight right approach")
}
