package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A transmission is often two things, and Approach answers the one its own
// priority puts first rather than the one the model happened to list first.
// A readback with a pan-pan behind it is the pan-pan.
func TestAPanPanSaidBehindAReadbackIsThePanPan(t *testing.T) {
	h := arriving(t, judgementStub{
		Intent: "readback", Confidence: 0.85, Slots: map[string]string{"runway": "25"},
		Also: []judgementStub{{Intent: "urgency", Confidence: 0.95, Slots: map[string]string{"problem": "sick passenger"}}},
	})
	result, err := h.Pilot(context.Background(), "cleared visual two five, test one two three, pan pan, sick passenger")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger pan pan")
	state := approachState(t, h)
	require.NotNil(t, state.Emergency)
	assert.Equal(t, "sick passenger", state.Emergency.Problem)
	assert.Equal(t, []string{"readback"}, state.AlsoHeard, "the act not answered is recorded, not dropped")
}

// One act is still one act: nothing is recorded beside it.
func TestOneActLeavesNothingBesideIt(t *testing.T) {
	assert.Empty(t, approachState(t, arriving(t)).AlsoHeard)
}
