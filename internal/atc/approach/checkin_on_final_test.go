package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival that checks in already on the final it is expecting is given no
// vector to it: any heading would turn it away from the runway.

// The visual expected: nothing is said until the pilot reports the field, and
// then the visual is cleared.
func TestAnArrivalOnFinalExpectingTheVisualIsNotVectoredAway(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}},
	}}, relativeTo(4, 0, trueCourse08R, 1600))
	text := pilotSays(t, h, "approach, test one two three, two thousand")
	require.Contains(t, text, "visual approach runway zero eight right")

	for range 3 {
		result, err := h.Advance(3*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "heading",
				"an aircraft on its final is not turned off it")
		}
	}
	assert.Nil(t, approachState(t, h).Vectoring, "no vectors for an aircraft on its final")

	cleared := pilotSays(t, h, "field in sight runway zero eight right")
	assert.Contains(t, cleared, "cleared visual approach runway zero eight right")
	assert.NotContains(t, cleared, "heading")

	// Read back, and on the final: Tower's.
	_, err := h.Pilot(context.Background(), "cleared visual approach runway zero eight right")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Approach.ReadBack)
	result, err := h.Advance(3*time.Second).World(relativeTo(3.5, 0, trueCourse08R, 1450)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Tower")
}

// The instrument approach expected: an arrival the radar shows established on
// it is cleared for it, with no heading, because it is flying the one it needs.
func TestAnArrivalEstablishedOnTheExpectedILSIsClearedWithoutAVector(t *testing.T) {
	h := vectoring(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
	}}, relativeTo(4, 0, trueCourse08R, 1600))

	result, err := h.Advance(3*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared ILS runway zero eight right approach")
	assert.NotContains(t, result.Transmission.Text, "heading")
	assert.Nil(t, approachState(t, h).Vectoring)
}
