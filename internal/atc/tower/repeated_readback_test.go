package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// takeoffReadBack is an aircraft cleared for takeoff that read the clearance
// back, with the model hearing every later turn as a readback.
func takeoffReadBack(t *testing.T) (*speaking, func(string) contract.Outcome, *scenario.Harness) {
	t.Helper()
	readback := judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}}
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		readback, readback, readback, readback,
	}}
	h, _ := ottawa(t, model)
	h.World(at("holdshort25", true))
	say := func(words string) contract.Outcome {
		result, err := h.Pilot(context.Background(), words)
		require.NoError(t, err)
		return result.Outcome
	}
	cleared := say("holding short two five, ready for departure")
	require.NotNil(t, cleared.Transmission)
	first := say("runway two five cleared for takeoff, test one two three")
	require.Nil(t, first.Transmission)
	require.Equal(t, "tower_readback_correct", first.NoActionReason)
	return model, say, h
}

// A pilot reading a clearance back again is asking whether it was heard; it
// is answered rather than met with silence or a "say again" (Departure P54).
func TestTowerAnswersARepeatedReadbackReadbackCorrect(t *testing.T) {
	_, say, _ := takeoffReadBack(t)
	again := say("runway two five cleared for takeoff, test one two three")
	require.NotNil(t, again.Transmission)
	assert.Equal(t, "TEST123, readback correct.", again.Transmission.Text)
	assert.False(t, again.Transmission.RequiresReadback)
}

// A repeat naming another runway is corrected, because a takeoff clearance
// read back wrong is never let stand; one that only leaves something out, or
// that the check cannot judge, is not asked for again.
func TestTowerCorrectsAWrongRepeatAndAsksNothingOfAShortOne(t *testing.T) {
	model, say, h := takeoffReadBack(t)

	model.readback = readbackVerdict{Verdict: "incorrect", Confidence: 0.94, Element: "runway", Missing: true}
	short := say("cleared for takeoff, test one two three")
	assert.Nil(t, short.Transmission)

	model.readback = readbackVerdict{Verdict: "correct", Confidence: 0.2}
	doubted := say("cleared for takeoff, test one two three")
	assert.Nil(t, doubted.Transmission, "a check that cannot say is not answered 'say again'")

	model.readback = readBackWrongly("runway", "25", "07")
	wrong := say("runway zero seven cleared for takeoff, test one two three")
	require.NotNil(t, wrong.Transmission)
	assert.Contains(t, wrong.Transmission.Text, "negative.")
	assert.True(t, wrong.Transmission.RequiresReadback)
	require.NotNil(t, towerState(t, h).Clearance)
	assert.False(t, towerState(t, h).Clearance.ReadBack)
}
