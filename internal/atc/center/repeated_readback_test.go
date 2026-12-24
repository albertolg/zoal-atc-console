package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// climbedAndReadBack is an aircraft given flight level three five zero that
// read it back, with the model hearing every later turn as a readback.
func climbedAndReadBack(t *testing.T) (*speaking, func(string) contract.Outcome, *scenario.Harness) {
	t.Helper()
	readback := judgementStub{Intent: "readback", Confidence: 0.95}
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"}},
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"}},
		readback, readback, readback,
	}}
	h := working(t, model)
	say := func(words string) contract.Outcome {
		result, err := h.Pilot(context.Background(), words)
		require.NoError(t, err)
		return result.Outcome
	}
	say("montreal center, flight level two three zero")
	require.True(t, centerState(t, h).Identified)
	say("request flight level three five zero")
	first := say("climb and maintain flight level three five zero")
	require.Nil(t, first.Transmission)
	require.Equal(t, "center_readback_correct", first.NoActionReason)
	return model, say, h
}

// A pilot reading back again what they already read back is asking whether
// it was heard. Silence leaves them asking, and out of Ottawa Departure's
// silence and then "say again" had AC42 reading one climb back three times
// (Departure P54).
func TestCenterAnswersARepeatedReadbackReadbackCorrect(t *testing.T) {
	_, say, _ := climbedAndReadBack(t)
	again := say("climb and maintain flight level three five zero")
	require.NotNil(t, again.Transmission)
	assert.Equal(t, "TEST123, readback correct.", again.Transmission.Text)
	assert.False(t, again.Transmission.RequiresReadback)
}

// A repeat saying another level is corrected; one that only leaves something
// out is let stand, because the whole of it already came back.
func TestCenterCorrectsAWrongRepeatAndLetsAShortOneStand(t *testing.T) {
	model, say, h := climbedAndReadBack(t)

	model.readback = readbackVerdict{Verdict: "incorrect", Confidence: 0.94, Element: "altitude", Missing: true}
	short := say("test one two three")
	assert.Nil(t, short.Transmission)
	assert.Equal(t, "center_already_read_back", short.NoActionReason)

	model.readback = readBackWrongly("altitude", "35000", "33000")
	wrong := say("climb and maintain flight level three three zero")
	require.NotNil(t, wrong.Transmission)
	assert.Equal(t, "TEST123, negative. climb and maintain flight level three five zero.", wrong.Transmission.Text)
	assert.True(t, wrong.Transmission.RequiresReadback)
	assert.False(t, centerState(t, h).Assigned.ReadBack)
}
