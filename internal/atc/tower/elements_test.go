package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// The runway clearance and the hand-on to Departure carry what they
// instructed as data (docs/architecture/traffic.md, "Uplink elements").
func TestTakeoffAndHandOnCarryTheirElements(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: twoDeparturePositions(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
		Strips: &oneStrip{strip: contract.Strip{
			Facility: "CYOW", Callsign: "TEST123", IFR: true, ClearanceID: "cx-1", DepartureFrequencyHz: 124650000,
		}},
	})
	h.World(departedAhead(holdingAs("A339"), 2.5, "A339"))
	cleared, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.NotEmpty(t, cleared.Transmission.Elements, cleared.Transmission.Text)
	assert.Equal(t, contract.OnRunway(contract.ElementLineUpAndWait, "25"), cleared.Transmission.Elements[0],
		"wake behind the A339 departing ahead: line up and wait, said and carried")

	h.World(lifted())
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Len(t, handed.Transmission.Elements, 1, handed.Transmission.Text)
	assert.Equal(t, contract.ElementContact, handed.Transmission.Elements[0].Kind)
	assert.Equal(t, contract.FrequencyHz(124650000), handed.Transmission.Elements[0].Frequency)
}
