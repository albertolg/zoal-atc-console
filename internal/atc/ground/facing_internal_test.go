package ground

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// winnipeg is CYWG's airport diagram as the console builds it from X-Plane's
// global apt.dat.
func winnipeg(t *testing.T) *diagram {
	t.Helper()
	body, err := os.ReadFile("testdata/cywg_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return newDiagram(surface)
}

// A route must leave the way the aircraft points. Here the aircraft is on Echo
// at the junction with Lima, facing east, so the route starts with the left
// turn onto Lima and not west along Echo behind it.
func TestATaxiRouteLeavesTheWayTheAircraftPoints(t *testing.T) {
	field := winnipeg(t)
	ownship := contract.AircraftState{
		LatitudeDeg: 49.907423, LongitudeDeg: -97.226819, HeadingDeg: 75.7, OnGround: true,
	}
	origin, meters, found := field.nearest(ownship)
	require.True(t, found)
	require.Less(t, meters, 20.0)
	goal, found := field.destination("18")
	require.True(t, found)

	path, _, routed := field.route(origin.ID, facingOf(ownship, origin), goal.candidates, goal.fromThreshold)
	require.True(t, routed)
	require.NotEmpty(t, path)
	first := field.nodes[path[0].To]
	ownshipPosition := ownship.Position()
	assert.LessOrEqual(t, headingDifference(ownshipPosition.BearingTo(first.Position()), ownship.HeadingDeg),
		float64(reverseDeg), "the first leg goes ahead of the aircraft")
	assert.NotEqual(t, "E", path[0].Taxiway, "Echo westbound is behind it")
	names, _ := field.routeLegs(origin.ID, path)
	assert.Equal(t, []string{"L", "K", "F", "T"}, names)

	// Facing the other way, west along Echo is ahead and is the route.
	ownship.HeadingDeg = 258
	path, _, routed = field.route(origin.ID, facingOf(ownship, origin), goal.candidates, goal.fromThreshold)
	require.True(t, routed)
	names, _ = field.routeLegs(origin.ID, path)
	assert.Equal(t, []string{"E", "W", "F", "T"}, names)
}

// When nothing is ahead, a route behind the aircraft is still given.
func TestADeadEndAheadStillGetsARoute(t *testing.T) {
	surface := contract.Surface{
		Nodes: []contract.SurfaceNode{
			{ID: "a", Kind: contract.SurfaceTaxiway, LatitudeDeg: 0.001, LongitudeDeg: 0.001},
			{ID: "b", Kind: contract.SurfaceTaxiway, LatitudeDeg: 0.001, LongitudeDeg: 0.000},
		},
		Edges: []contract.SurfaceEdge{{From: "a", To: "b", Taxiway: "A"}},
	}
	field := newDiagram(surface)
	// Facing east at a, where the only way is west.
	ownship := contract.AircraftState{LatitudeDeg: 0.001, LongitudeDeg: 0.001, HeadingDeg: 90, OnGround: true}
	path, _, routed := field.route("a", facingOf(ownship, field.nodes["a"]), []contract.SurfaceNode{field.nodes["b"]}, nil)
	require.True(t, routed)
	names, _ := field.routeLegs("a", path)
	assert.Equal(t, []string{"A"}, names)
}

// An aircraft at a stand is pushed back and turned before it taxis, so its
// heading there says nothing about how the route starts.
func TestAnAircraftAtAStandIsNotHeldToItsHeading(t *testing.T) {
	stand := contract.SurfaceNode{ID: "s", Kind: contract.SurfaceParking}
	assert.False(t, facingOf(contract.AircraftState{LatitudeDeg: 49.9, LongitudeDeg: -97.2, HeadingDeg: 10}, stand).known)
	taxiway := contract.SurfaceNode{ID: "t", Kind: contract.SurfaceTaxiway}
	assert.True(t, facingOf(contract.AircraftState{LatitudeDeg: 49.9, LongitudeDeg: -97.2, HeadingDeg: 10}, taxiway).known)
}
