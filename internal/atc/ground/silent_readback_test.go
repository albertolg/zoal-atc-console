package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// taxiReadBack is a taxi read back at a field in one country, and what Ground made of it.
func taxiReadBack(t *testing.T, country, words string, verdict readbackVerdict) (atcruntime.Result, *scenario.Harness) {
	t.Helper()
	h := groundGiven(t, ground.Dependencies{
		Model: &speaking{readback: verdict, turns: []judgementStub{
			{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
			{Intent: "readback", Confidence: 0.94, Slots: map[string]string{"callsign": "test 123"}},
		}},
		Surfaces: surfaces(), Stations: stations(),
		Airports: contract.AirportsFunc(func(_ context.Context, id string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: id, Country: country}, true, nil
		}),
	})
	h.World(at("gate12"))
	issued, err := h.Pilot(t.Context(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	result, err := h.Pilot(t.Context(), words)
	require.NoError(t, err)
	return result, h
}

const rightReadback = "runway zero seven, charlie alpha, hold short zero seven, test one two three"

// FAA JO 7110.65 has nothing for a controller to say to a right readback. It still ends
// the reminder and is recorded, so nobody is asked for it again.
func TestARightReadbackIsNotAnsweredInTheUnitedStates(t *testing.T) {
	result, h := taxiReadBack(t, "USA United States", rightReadback, readBackCorrectly())
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "ground_readback_correct", result.NoActionReason)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.True(t, state.Taxi.ReadBack)
	assert.True(t, state.Taxi.Heard)

	elsewhere, _ := taxiReadBack(t, "CAN Canada", rightReadback, readBackCorrectly())
	require.NotNil(t, elsewhere.Transmission)
	assert.Equal(t, "TEST123, readback correct.", elsewhere.Transmission.Text)
}

func TestAWrongReadbackIsStillAnsweredInTheUnitedStates(t *testing.T) {
	missing, h := taxiReadBack(t, "USA United States", "runway zero seven, charlie alpha, test one two three", leftOut("hold_short", "07"))
	require.NotNil(t, missing.Transmission)
	assert.Contains(t, missing.Transmission.Text, "hold short")
	assert.False(t, groundState(t, h).Taxi.ReadBack)

	nobody, h := taxiReadBack(t, "USA United States", "runway zero seven, charlie alpha, hold short zero seven", readBackCorrectly())
	if nobody.Transmission != nil {
		assert.Contains(t, nobody.Transmission.Text, "verify")
		assert.False(t, groundState(t, h).Taxi.ReadBack)
	}
}
