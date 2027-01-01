package tower_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// washingtonWithStand is Washington National with one more stand, of this name.
func washingtonWithStand(t *testing.T, name string) contract.Surface {
	t.Helper()
	field := washington(t)
	field.Nodes = append(field.Nodes, contract.SurfaceNode{
		ID: "stand", Kind: contract.SurfaceParking, Name: name,
		LatitudeDeg: national["elsewhere"][0], LongitudeDeg: national["elsewhere"][1],
	})
	return field
}

// ENY4067 landed at Green Bay and was sent to gate A6 across runway 18. Tower read the
// gate as runway 6, kept the aircraft to depart and cleared it for takeoff. Here the
// gate has the number of runway 19, which is just across 15.
func TestACrossingOnTheWayToAGateGoesBackToGround(t *testing.T) {
	for _, gate := range []string{"A19", "Gate 19", "19A", "19"} {
		t.Run(gate, func(t *testing.T) {
			h := towerAt(t, washingtonWithStand(t, gate))
			_, err := h.Coordination(t.Context(), lentToCross("15", gate))
			require.NoError(t, err)
			crossed := checksIn(t, h.World(atNational("juliett line for 15", 0)))
			require.NotNil(t, crossed.Transmission)
			assert.Equal(t, "TEST123, cross runway one five.", crossed.Transmission.Text)

			_, err = h.World(atNational("on 15", 15)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			over, err := h.World(atNational("past the far line", 12)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, over.Transmission)
			assert.Contains(t, over.Transmission.Text, "contact Ground")
			for _, sent := range over.Coordination {
				assert.NotEqual(t, "tower.taxi_complete", sent.Kind, "its taxi is not over")
			}
			assert.Empty(t, towerState(t, h).ExpectedRunway, "it is not a departure")
		})
	}
}

// The field has a stand called 19 too. Ground says whether another crossing follows only
// on the way to a runway.
func TestARunwayWithAStandOfTheSameNameIsStillTheRunway(t *testing.T) {
	h := towerAt(t, washingtonWithStand(t, "19"))
	_, err := h.Coordination(t.Context(), lentSaying(t, "15", "19", false))
	require.NoError(t, err)
	crossed := checksIn(t, h.World(atNational("juliett line for 15", 0)))
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway one five, hold short of runway one niner.", crossed.Transmission.Text)
}

// Where Ground does not say where the taxi goes, the crossing ends on the other side.
func TestACrossingWithNoDestinationGoesBackToGround(t *testing.T) {
	h := towerAt(t, washington(t))
	_, err := h.Coordination(t.Context(), lentToCross("15", ""))
	require.NoError(t, err)
	crossed := checksIn(t, h.World(atNational("juliett line for 15", 0)))
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway one five.", crossed.Transmission.Text)
}
