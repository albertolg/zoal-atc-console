package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A transmission is often two things, and Center answers the one its own
// priority puts first rather than the one the model happened to list first.
// A readback with a mayday behind it is the mayday.
func TestAMaydaySaidBehindAReadbackIsTheMayday(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "readback", Confidence: 0.85, Slots: map[string]string{"altitude_ft": "24000"},
		Also: []judgementStub{{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "smoke in the cabin"}}},
	})
	result, err := h.Pilot(context.Background(), "descend flight level two four zero, test one two three, mayday, smoke in the cabin")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger mayday")
	state := centerState(t, h)
	require.NotNil(t, state.Emergency)
	assert.Equal(t, []string{"readback"}, state.AlsoHeard, "the act not answered is recorded, not dropped")
}

// One act is still one act: nothing is recorded beside it.
func TestOneActLeavesNothingBesideIt(t *testing.T) {
	assert.Empty(t, centerState(t, identified(t)).AlsoHeard)
}
