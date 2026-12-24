package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Approach tells its frequency first, and then the chosen arrival what the
// change means for it (#1237).
func TestApproachTellsItsFrequencyBeforeTheArrival(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "3000"}},
	}}
	h, field, _ := turningField(t, model, relativeTo(40, 6, 99, 15000))
	_, err := h.Pilot(context.Background(), "descend and maintain three thousand, test one two three")
	require.NoError(t, err)

	field.set("26L")
	changed, err := h.Advance(flown).World(relativeTo(38, 6, 99, 14000)).RunwayChanged(context.Background(), "CYOW 08R to 26L", true)
	require.NoError(t, err)
	require.NotNil(t, changed.Transmission)
	assert.Equal(t, "attention all aircraft, runway change, runway two six left now in use. "+
		"TEST123, runway change. Expect ILS runway two six left approach.", changed.Transmission.Text)
}
