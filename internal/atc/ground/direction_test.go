package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
)

// Ground words the taxi by the taxiway's direction in the field's runway, not
// the aircraft's: going west from the east end of Los Angeles's terminals is on
// Charlie while the field lands and departs to the west, and on Bravo when it
// has turned round.
func TestATaxiKeepsToTheTaxiwaysDirection(t *testing.T) {
	body, err := os.ReadFile("testdata/klax_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	for inUse, want := range map[string]string{"24R": "C", "06L": "B"} {
		t.Run(inUse, func(t *testing.T) {
			h := groundGiven(t, ground.Dependencies{
				Model:    judging("taxi_request", 0.95, map[string]string{"destination": "runway 07L"}),
				Stations: stations(),
				Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
				Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
					return contract.RunwayInUse{Runway: inUse}, true, nil
				}),
			})
			h.World(contract.WorldView{Ownship: contract.AircraftState{
				LatitudeDeg: 33.9410, LongitudeDeg: -118.3850, HeadingDeg: 260, OnGround: true,
			}})
			_, err := h.Pilot(t.Context(), "ready to taxi, runway zero seven left")
			require.NoError(t, err)
			state := groundState(t, h)
			require.NotNil(t, state.Taxi)
			other := map[string]string{"C": "B", "B": "C"}[want]
			assert.Contains(t, state.Taxi.Route, want)
			assert.Less(t, metersAlong(surface, state.Taxi.Path, other), metersAlong(surface, state.Taxi.Path, want), "%v", state.Taxi.Route)
		})
	}
}

// metersAlong is how far a route goes along one taxiway, in metres.
func metersAlong(surface contract.Surface, path []string, taxiway string) float64 {
	nodes := map[string]contract.SurfaceNode{}
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	total := 0.0
	for i := 1; i < len(path); i++ {
		for _, edge := range surface.Edges {
			if edge.Taxiway == taxiway && ((edge.From == path[i-1] && edge.To == path[i]) || (edge.To == path[i-1] && edge.From == path[i])) {
				from, to := nodes[edge.From], nodes[edge.To]
				position := from.Position()
				total += position.SurfaceMeters(to.Position())
				break
			}
		}
	}
	return total
}
