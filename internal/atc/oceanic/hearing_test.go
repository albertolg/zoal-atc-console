package oceanic_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Oceanic answers the act its own priority puts first, not the one the model
// listed first, so a mayday behind a position report is answered as a mayday.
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

// One act records nothing beside it.
func TestOneActLeavesNothingBesideIt(t *testing.T) {
	h := working(t, &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.9, Slots: map[string]string{"altitude_ft": "35000"},
	}}})
	_, err := h.Pilot(context.Background(), "gander, test one two three, flight level three five zero")
	require.NoError(t, err)
	assert.Empty(t, oceanicState(t, h).AlsoHeard)
}

// "Position … flight level three five zero … request flight level three seven
// zero" was answered as the report, and the pilot had to ask again (#1317).
func TestAReportAskingForALevelIsAnsweredWithBoth(t *testing.T) {
	h := working(t, &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.9, Slots: map[string]string{"altitude_ft": "35000", "next_fix": "DOGAL"},
		Also: []judgementStub{{Intent: "level_request", Confidence: 0.93, Slots: map[string]string{"altitude_ft": "37000"}}},
	}}})
	result, err := h.Pilot(context.Background(), "gander, test one two three, flight level three five zero, next DOGAL, request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "DOGAL", "the report is acknowledged")
	assert.Contains(t, result.Transmission.Text, "flight level three seven zero")
	assert.Equal(t, 1, strings.Count(result.Transmission.Text, "TEST123"), "one transmission, addressed once")
	assert.True(t, result.Transmission.RequiresReadback)

	state := oceanicState(t, h)
	assert.Equal(t, 35000, state.ReportedAltitudeFt)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 37000, state.Assigned.AltitudeFt)
	assert.NotContains(t, state.Assigned.Text, "DOGAL", "said again, the level is the level alone")
}

// A request that names no level is not answered with the report: the report
// is acknowledged, as before.
func TestAReportWithARequestNamingNoLevelIsAcknowledgedAlone(t *testing.T) {
	h := working(t, &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.9, Slots: map[string]string{"altitude_ft": "35000"},
		Also: []judgementStub{{Intent: "level_request", Confidence: 0.93}},
	}}})
	result, err := h.Pilot(context.Background(), "gander, test one two three, flight level three five zero, request higher")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.False(t, result.Transmission.RequiresReadback)
	assert.Nil(t, oceanicState(t, h).Assigned)
}
