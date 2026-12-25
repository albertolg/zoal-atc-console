package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ground checks for a missing taxiway itself, even when the model calls the
// readback correct.
func TestARouteReadBackWithATaxiwayMissingIsCorrected(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"callsign": "test 123"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	issued, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.Contains(t, issued.Transmission.Text, "via Charlie, Alpha, Bravo")

	result, err := h.Pilot(context.Background(), "taxi runway two five via charlie bravo, hold short one four, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "readback correct")
	assert.Contains(t, result.Transmission.Text, "via Charlie, Alpha, Bravo", "the route is given again")
}
