package ground

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ottawa is CYOW's airport diagram as the console builds it from X-Plane's
// global apt.dat.
func ottawa(t *testing.T) *diagram {
	t.Helper()
	body, err := os.ReadFile("testdata/cyow_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return newDiagram(surface)
}

// A route on taxiways that starts behind the aircraft is preferred to one that
// starts ahead but runs along a runway. Here the aircraft is on Echo facing
// south: ahead leads down runway 14/32, and behind, Echo north and Bravo avoid
// runway pavement altogether.
func TestATaxiwayRouteBehindBeatsARunwayAhead(t *testing.T) {
	field := ottawa(t)
	ownship := contract.AircraftState{
		LatitudeDeg: 45.315905446272616, LongitudeDeg: -75.66092026929493,
		HeadingDeg: 147.3885290486047, OnGround: true,
	}
	origin, _, found := field.nearest(ownship)
	require.True(t, found)
	goal, found := field.destination("Cargo Gate 40")
	require.True(t, found)

	path, _, routed := field.route(origin.ID, facingOf(ownship, origin), goal.candidates, goal.fromThreshold)
	require.True(t, routed)
	for _, edge := range path {
		assert.False(t, edge.OnRunway, "%s to %s is runway %s pavement", edge.From, edge.To, edge.Taxiway)
	}
	_, alongRunways := field.routeLegs(origin.ID, path)
	assert.Empty(t, alongRunways)
	assert.Less(t, field.pathMeters(origin.ID, path), 1000.0+stopMeters, "Echo north and Bravo over one hold line, not the long way round")
}

// Where taxiways alone do not reach, a route along a runway is still given.
func TestARunwayIsStillARouteWhenNothingElseReaches(t *testing.T) {
	field := ottawa(t)
	var runwayOnly []contract.SurfaceNode
	reachable := map[string]bool{}
	for _, edge := range field.surface.Edges {
		if !edge.OnRunway {
			reachable[edge.From], reachable[edge.To] = true, true
		}
	}
	for _, edge := range field.surface.Edges {
		if edge.OnRunway && !reachable[edge.To] {
			runwayOnly = append(runwayOnly, field.nodes[edge.To])
		}
	}
	require.NotEmpty(t, runwayOnly, "Ottawa has nodes reached only along a runway")
	origin := field.nodes["n226"]
	path, _, routed := field.route(origin.ID, facing{}, runwayOnly[:1], nil)
	require.True(t, routed)
	assert.NotEmpty(t, path)
}
