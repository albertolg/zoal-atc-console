package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// Out of Toronto WJA647 was lent by Ground South to cross 23 on its way to
// 15L. Across, Tower sent it to whichever Ground sector the far side of the
// runway falls in — Ground North, 121.65 — which had no taxi for it. Ground
// South went on waiting for an aircraft that never came back, the aircraft
// reached the 15L hold line, and nobody handed it to Tower while every
// departure queued behind it. A crossing goes back to the position that lent
// it.
func TestACrossingGoesBackToTheGroundPositionThatLentIt(t *testing.T) {
	south := contract.StationView{ID: "RKSI_GND_3", Facility: "RKSI", Role: contract.RoleGround, FrequencyHz: 121_900_000}
	north := contract.StationView{ID: "RKSI_GND_2", Facility: "RKSI", Role: contract.RoleGround, FrequencyHz: 121_650_000}
	h := working(t, "RKSI", "RKSI_TWR", tower.Dependencies{
		Model: judging("contact", 0.95, nil),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return closeParallels(), true, nil
		}),
		Runways: newAuthority(),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{north, south}, nil
		}),
		Sectors: contract.SectorsFunc(func(_ context.Context, _ string, role contract.Role, _ contract.AircraftState) (contract.StationView, bool, error) {
			if role == contract.RoleGround {
				return north, true, nil
			}
			return contract.StationView{}, false, nil
		}),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 240, SpeedKts: 8}),
	})
	lent := lentToCross("33L", "33R")
	lent.FromStation = south.ID
	_, err := h.Coordination(context.Background(), lent)
	require.NoError(t, err)
	h.World(acrossAt(-120, 1900))

	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)

	beyond := getsAcross(t, h)
	assert.Contains(t, beyond.Transmission.Text, "one two one point niner",
		"back on the channel of the position that lent it")
	require.Len(t, beyond.Coordination, 1)
	assert.Equal(t, contract.RoleGround, beyond.Coordination[0].To)
	assert.Equal(t, south.ID, beyond.Coordination[0].StationID, "addressed to the lender, not the sector over the far side")
}
