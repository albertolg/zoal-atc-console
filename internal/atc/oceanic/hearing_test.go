package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A transmission is often two things, and Oceanic answers the one its own
// priority puts first rather than the one the model happened to list first.
// A position report with a mayday behind it is the mayday.
func TestAMaydaySaidBehindAPositionReportIsTheMayday(t *testing.T) {
	h := working(t, &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.9, Slots: map[string]string{"altitude_ft": "35000"},
		Also: []judgementStub{{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}}},
	}}})
	result, err := h.Pilot(context.Background(), "gander, test one two three, flight level three five zero, mayday, engine failure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger mayday")
	state := oceanicState(t, h)
	require.NotNil(t, state.Emergency)
	assert.Equal(t, []string{"position_report"}, state.AlsoHeard, "the act not answered is recorded, not dropped")
}

// One act is still one act: nothing is recorded beside it.
func TestOneActLeavesNothingBesideIt(t *testing.T) {
	h := working(t, &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.9, Slots: map[string]string{"altitude_ft": "35000"},
	}}})
	_, err := h.Pilot(context.Background(), "gander, test one two three, flight level three five zero")
	require.NoError(t, err)
	assert.Empty(t, oceanicState(t, h).AlsoHeard)
}
