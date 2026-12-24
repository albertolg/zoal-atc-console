package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Out of Singapore AC21 was sent 6.7 km by Uniform, Lima, Charlie fourteen and
// Delta to a hold Tango reached in 4.0, because a route was the fewest segments
// and a straight taxiway drawn in many short pieces lost to a detour drawn in a
// few long ones (G68). A route is the shortest distance.
func TestARouteIsTheShortestDistanceNotTheFewestSegments(t *testing.T) {
	node := func(id string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	surface := contract.Surface{
		Nodes: []contract.SurfaceNode{
			node("s", 0, 0), node("u1", 0, 0.0025), node("u2", 0, 0.005), node("u3", 0, 0.0075),
			node("l1", 0.01, 0.005), node("h", 0, 0.01),
		},
		Edges: []contract.SurfaceEdge{
			// The detour first, so a tie on segments would keep it.
			{From: "s", To: "l1", Taxiway: "L"}, {From: "l1", To: "h", Taxiway: "L"},
			{From: "s", To: "u1", Taxiway: "U"}, {From: "u1", To: "u2", Taxiway: "U"},
			{From: "u2", To: "u3", Taxiway: "U"}, {From: "u3", To: "h", Taxiway: "U"},
		},
	}
	d := newDiagram(surface)
	path, found := d.shortest("s", "h", true, facing{}, false)
	require.True(t, found)
	names, _ := d.routeLegs("s", path)
	assert.Equal(t, []string{"U"}, names)
}

// Among the full-length entries to a runway, the nearest to taxi to wins, not
// the one nearest the threshold.
func TestTheNearestFullLengthEntryIsTheOneTaxied(t *testing.T) {
	node := func(id string, kind contract.SurfaceNodeKind, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, LatitudeDeg: lat, LongitudeDeg: lon, Runway: "02C"}
	}
	far := node("far", contract.SurfaceRunwayHold, 0, 0.03)
	near := node("near", contract.SurfaceRunwayHold, 0, 0.01)
	surface := contract.Surface{
		Nodes: []contract.SurfaceNode{node("s", contract.SurfaceTaxiway, 0, 0), far, near},
		Edges: []contract.SurfaceEdge{{From: "s", To: "far", Taxiway: "D"}, {From: "s", To: "near", Taxiway: "T"}},
	}
	d := newDiagram(surface)
	// The far one is a few metres nearer the threshold; both are full length.
	_, chosen, found := d.route("s", facing{}, []contract.SurfaceNode{far, near}, []float64{116, 187})
	require.True(t, found)
	assert.Equal(t, "near", chosen.ID)
}
