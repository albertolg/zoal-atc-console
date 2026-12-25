package ground

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func losAngeles(t *testing.T) *diagram {
	t.Helper()
	body, err := os.ReadFile("testdata/klax_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return newDiagram(surface)
}

// preferred is the ways a taxiway may be taken without counting as longer, for
// the pieces that have a direction.
func (d *diagram) preferred(taxiway string) []string {
	var ways []string
	for wrong := range d.against {
		if name, found := d.taxiwayBetween(wrong[1], wrong[0]); found && name == taxiway {
			way := compassPoint(bearingBetween(d.nodes[wrong[1]], d.nodes[wrong[0]]))
			if !slices.Contains(ways, way) {
				ways = append(ways, way)
			}
		}
	}
	return ways
}

// Los Angeles has two taxiways between its terminals and each runway complex.
// The one beside the runway goes to the departure threshold and the other goes
// back, and both turn round with the field.
func TestParallelTaxiwaysAreWorkedOneWayEach(t *testing.T) {
	field := losAngeles(t)
	west := field.directed("24R")
	assert.Equal(t, []string{"east"}, west.preferred("B"))
	assert.Equal(t, []string{"west"}, west.preferred("C"))
	assert.Equal(t, []string{"east"}, west.preferred("E"))
	assert.Equal(t, []string{"west"}, west.preferred("D"))

	east := field.directed("06L")
	assert.Equal(t, []string{"west"}, east.preferred("B"))
	assert.Equal(t, []string{"east"}, east.preferred("C"))

	assert.Empty(t, field.against, "the diagram it was made from is not changed")
	assert.Empty(t, field.directed("").against, "no runway known, no direction")
}

// On 25 December 2026 an aircraft at the east end of Charlie waited ten minutes
// to taxi west to 24L while departures for 25R came east along Charlie.
// Departures for 25R now keep to Bravo, and the way west is Charlie.
func TestDeparturesForTwoRunwaysDoNotMeetOnOneTaxiway(t *testing.T) {
	field := losAngeles(t).directed("24R")
	south, found := field.destination("runway 25R")
	require.True(t, found)
	north, found := field.destination("runway 24L")
	require.True(t, found)

	taken := map[[2]string]bool{}
	routes := 0
	for _, stand := range field.surface.Nodes {
		if stand.Kind != contract.SurfaceParking || routes == 12 {
			continue
		}
		path, _, routed := field.route(stand.ID, facing{}, south.candidates, south.fromThreshold)
		if !routed {
			continue
		}
		onC := 0.0
		for _, edge := range path {
			taken[[2]string{edge.From, edge.To}] = true
			if edge.Taxiway == "C" && field.against[[2]string{edge.From, edge.To}] {
				from, to := field.nodes[edge.From], field.nodes[edge.To]
				position := from.Position()
				onC += position.SurfaceMeters(to.Position())
			}
		}
		assert.Less(t, onC, 400.0, "stand %s to 25R goes east along Charlie", stand.Name)
		routes++
	}
	require.Equal(t, 12, routes)

	start, _, found := field.nearest(contract.AircraftState{LatitudeDeg: 33.9410, LongitudeDeg: -118.3850})
	require.True(t, found)
	path, _, routed := field.route(start.ID, facing{}, north.candidates, north.fromThreshold)
	require.True(t, routed)
	for _, edge := range path {
		assert.False(t, taken[[2]string{edge.To, edge.From}], "meets a departure for 25R on %s", edge.Taxiway)
	}
}

// It is a preference: a route goes against it where the other way is much
// further, so nowhere becomes unreachable and no route much longer.
func TestADirectionCostsLittleAndClosesNothing(t *testing.T) {
	plain := losAngeles(t)
	field := plain.directed("24R")
	runway, found := field.destination("runway 25R")
	require.True(t, found)
	checked := 0
	for _, stand := range field.surface.Nodes {
		if stand.Kind != contract.SurfaceParking || checked == 12 {
			continue
		}
		before, _, routed := plain.route(stand.ID, facing{}, runway.candidates, runway.fromThreshold)
		if !routed {
			continue
		}
		after, _, routed := field.route(stand.ID, facing{}, runway.candidates, runway.fromThreshold)
		require.True(t, routed, stand.Name)
		assert.Less(t, plain.pathMeters(stand.ID, after)-plain.pathMeters(stand.ID, before), 300.0, stand.Name)
		checked++
	}
	require.Equal(t, 12, checked)
}
