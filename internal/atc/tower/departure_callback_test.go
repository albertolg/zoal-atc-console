package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure sent to Departure and still calling here is on the wrong
// frequency, and it is told the right one again. Out of Ottawa the pilot swapped
// to the tower's second channel instead of Departure's, called "Ottawa
// departure, AC21 with you" at a thousand feet, and — airborne on this
// frequency being read as an arrival — was cleared to land on the runway they
// had just left, then sent around.
func TestADepartureCallingBackIsSentToDepartureAgain(t *testing.T) {
	for _, intent := range []string{"contact", "inbound_report", "radio_check"} {
		t.Run(intent, func(t *testing.T) {
			h, _, _ := clearedForTakeoff(t, judgementStub{Intent: intent, Confidence: 0.9})
			handed, err := h.World(at("threshold25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, handed.Transmission)
			require.Contains(t, handed.Transmission.Text, "contact Departure")

			result, err := h.World(at("fivemile25", false)).Pilot(context.Background(), "ottawa departure, test one two three with you")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, handed.Transmission.Text, result.Transmission.Text)
			assert.NotContains(t, result.Transmission.Text, "cleared to land")
			assert.Nil(t, towerState(t, h).Clearance, "nothing is cleared")
		})
	}
}

// The same aircraft at the other end of its flight is not calling back. Flown
// CYOW to CYYZ, it called Toronto Tower on final for 05 and was told "contact
// Departure one two eight point one seven five": Ottawa Tower's handoff off 32,
// two hours earlier, was still what this position remembered, because a flight
// keeps one ID for its whole journey. A call from another field's tower starts
// from nothing.
func TestAnotherAirportsTowerDoesNotRememberTheDeparture(t *testing.T) {
	h, _, _ := clearedForTakeoff(t, judgementStub{Intent: "inbound_report", Confidence: 0.9})
	handed, err := h.World(at("threshold25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Departure")
	require.Equal(t, "CYOW", towerState(t, h).Facility)

	h.Station(contract.StationView{ID: "CYYZ_TWR", Facility: "CYYZ", FrequencyHz: towerChannel})
	result, err := h.World(at("fivemile25", false)).Pilot(context.Background(), "toronto tower, test one two three on final runway zero five")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact Departure")
	}
	state := towerState(t, h)
	assert.Equal(t, "CYYZ", state.Facility)
	assert.Empty(t, state.HandedTo, "Ottawa's handoff is not Toronto's")
	assert.Empty(t, state.ExpectedRunway, "nor Ottawa's runway")
}
