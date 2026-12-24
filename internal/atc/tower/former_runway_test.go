package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// The simulator's signs at a renumbered runway still say the old number. A
// pilot who reads one out is understood, and hears the number on the chart.
func TestAPilotReadingTheOldNumberOffTheSignIsClearedOnTheRunwaysNumberNow(t *testing.T) {
	field := cyow()
	field.Runways = field.Runways[:1]
	field.Runways[0].Ends[0].Ident, field.Runways[0].Ends[0].Former = "08", "07"
	field.Runways[0].Ends[1].Ident, field.Runways[0].Ends[1].Former = "26", "25"
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: readyThenReadsBack("25"), Runways: newAuthority(), Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	h.World(at("threshold25", true))

	result, err := h.Pilot(context.Background(), "holding short runway two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway two six")
	assert.NotContains(t, result.Transmission.Text, "two five,")
	require.NotNil(t, towerState(t, h).Clearance)
	assert.Equal(t, "26", towerState(t, h).Clearance.Runway)
}
