package approach_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// vectoredAndReadBack is an arrival on vectors whose vector has been read
// back, with the model hearing every later turn as a readback.
func vectoredAndReadBack(t *testing.T) (*speaking, func(string) contract.Outcome, approach.Assignment) {
	t.Helper()
	readback := judgementStub{Intent: "readback", Confidence: 0.95}
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
		readback, readback, readback,
	}}
	h := vectoringWith(t, model, flying(relativeTo(15, 4, 279, 3000), "A319", 210), nil, characteristics(), ils08R)
	vectors, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, vectors.Transmission)
	require.Contains(t, vectors.Transmission.Text, "heading")

	say := func(words string) contract.Outcome {
		result, err := h.Pilot(context.Background(), words)
		require.NoError(t, err)
		return result.Outcome
	}
	first := say("heading as assigned, test one two three")
	require.Nil(t, first.Transmission, "a correct readback is answered with silence")
	assigned := approachState(t, h).Assigned
	require.NotNil(t, assigned)
	require.True(t, assigned.ReadBack)
	return model, say, *assigned
}

// A pilot reading back again what they already read back is asking whether
// it was heard; "say again" asks for it a third time, and Departure went
// round that loop out of Ottawa (Departure P54).
func TestApproachAnswersARepeatedReadbackReadbackCorrect(t *testing.T) {
	_, say, _ := vectoredAndReadBack(t)
	again := say("heading as assigned, test one two three")
	require.NotNil(t, again.Transmission)
	assert.Equal(t, "TEST123, readback correct.", again.Transmission.Text)
	assert.False(t, again.Transmission.RequiresReadback)
}

// A repeat with a different value in it is corrected; one that only leaves
// something out is not, because the whole of it already came back.
func TestApproachCorrectsAWrongRepeatAndLetsAShortOneStand(t *testing.T) {
	model, say, assigned := vectoredAndReadBack(t)

	model.readback = readbackVerdict{Verdict: "incorrect", Confidence: 0.94, Element: "altitude", Missing: true}
	short := say("test one two three")
	assert.Nil(t, short.Transmission)

	model.readback = readBackWrongly("heading", fmt.Sprint(assigned.HeadingDeg), "300")
	wrong := say("heading three zero zero, test one two three")
	require.NotNil(t, wrong.Transmission)
	assert.Contains(t, wrong.Transmission.Text, "negative.")
	assert.True(t, wrong.Transmission.RequiresReadback)
}
