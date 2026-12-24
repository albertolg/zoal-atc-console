package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A straight taxiway running north for about 445 metres, A at the south end
// and B at the north, with a runway segment beyond B.
func standJoinSurface() (contract.Surface, []bool) {
	return contract.Surface{
		Nodes: []contract.SurfaceNode{
			{ID: "A", Kind: contract.SurfaceTaxiway, LatitudeDeg: 45.0000, LongitudeDeg: -75.0000},
			{ID: "B", Kind: contract.SurfaceTaxiway, LatitudeDeg: 45.0040, LongitudeDeg: -75.0000},
			{ID: "R", Kind: contract.SurfaceTaxiway, LatitudeDeg: 45.0080, LongitudeDeg: -75.0000},
		},
		Edges: []contract.SurfaceEdge{
			{From: "A", To: "B", Taxiway: "B", OneWay: true},
			{From: "B", To: "R", Taxiway: "09/27", OnRunway: true},
		},
	}, []bool{false, true}
}

func edgesOf(surface contract.Surface, id string) []contract.SurfaceEdge {
	var out []contract.SurfaceEdge
	for _, edge := range surface.Edges {
		if edge.From == id || edge.To == id {
			out = append(out, edge)
		}
	}
	return out
}

func nodeOf(surface contract.Surface, id string) contract.SurfaceNode {
	for _, node := range surface.Nodes {
		if node.ID == id {
			return node
		}
	}
	return contract.SurfaceNode{}
}

// Ottawa's Gate 16 was joined to the far end of Bravo, 225 metres off, when
// Bravo passes 119 metres from it: the lights ran past the gate and back.
func TestAGateJoinsTheTaxiwayWhereItComesNearest(t *testing.T) {
	surface, protected := standJoinSurface()
	// About 100 m east of the middle of A-B: 220 m from either end.
	attachStands(&surface, []Stand{{Name: "Gate 1", LatitudeDeg: 45.0020, LongitudeDeg: -74.9987}}, protected)

	leadIn := edgesOf(surface, "s0")
	require.Len(t, leadIn, 1)
	join := nodeOf(surface, leadIn[0].To)
	assert.Equal(t, contract.SurfaceTaxiway, join.Kind)
	assert.InDelta(t, 45.0020, join.LatitudeDeg, 0.0001, "joined beside the gate, not at an end")
	assert.InDelta(t, -75.0000, join.LongitudeDeg, 0.00001)
	joinPosition := join.Position()
	assert.Less(t, joinPosition.SurfaceMeters(geo.At(45.0020, -74.9987)), 110.0)

	// The taxiway is two halves through the join, each keeping its name and
	// its direction.
	halves := edgesOf(surface, join.ID)
	require.Len(t, halves, 3, "two halves and the lead-in")
	assert.Contains(t, halves, contract.SurfaceEdge{From: "A", To: join.ID, Taxiway: "B", OneWay: true})
	assert.Contains(t, halves, contract.SurfaceEdge{From: join.ID, To: "B", Taxiway: "B", OneWay: true})
	for _, edge := range surface.Edges {
		assert.False(t, edge.From == "A" && edge.To == "B", "the whole segment is gone")
	}
}

// A node about as near as the segment is the join: nothing is split for a few
// metres.
func TestAGateBesideANodeJoinsTheNode(t *testing.T) {
	surface, protected := standJoinSurface()
	// 50 m east of A, a little north of it.
	attachStands(&surface, []Stand{{Name: "Gate 2", LatitudeDeg: 45.0001, LongitudeDeg: -74.99936}}, protected)

	leadIn := edgesOf(surface, "s0")
	require.Len(t, leadIn, 1)
	assert.Equal(t, "A", leadIn[0].To)
	assert.Len(t, surface.Nodes, 4, "no join node")
}

// Runway pavement and the protected area are never joined halfway along: that
// would be a way onto the runway past the hold line.
func TestAGateIsNeverJoinedHalfwayAlongARunway(t *testing.T) {
	surface, protected := standJoinSurface()
	// Beside the middle of the runway segment B-R.
	attachStands(&surface, []Stand{{Name: "Gate 3", LatitudeDeg: 45.0055, LongitudeDeg: -74.9990}}, protected)

	leadIn := edgesOf(surface, "s0")
	require.Len(t, leadIn, 1)
	assert.Contains(t, []string{"A", "B", "R"}, leadIn[0].To)
	assert.NotEqual(t, "R", leadIn[0].To, "R is further than B")
	for _, node := range surface.Nodes {
		assert.NotEqual(t, byte('j'), node.ID[0], "nothing split")
	}
}

// Two gates beside one segment both join it, the second on a half of what the
// first split.
func TestTwoGatesBesideOneTaxiwayEachJoinIt(t *testing.T) {
	surface, protected := standJoinSurface()
	attachStands(&surface, []Stand{
		{Name: "Gate 4", LatitudeDeg: 45.0012, LongitudeDeg: -74.9990},
		{Name: "Gate 5", LatitudeDeg: 45.0028, LongitudeDeg: -74.9990},
	}, protected)

	for _, stand := range []string{"s0", "s1"} {
		leadIn := edgesOf(surface, stand)
		require.Len(t, leadIn, 1)
		join := nodeOf(surface, leadIn[0].To)
		assert.Equal(t, byte('j'), join.ID[0], "%s joined along the taxiway", stand)
		assert.Len(t, edgesOf(surface, join.ID), 3)
	}
	// A is still connected to B through both joins, in order.
	next := map[string]string{}
	for _, edge := range surface.Edges {
		if edge.Taxiway == "B" {
			next[edge.From] = edge.To
		}
	}
	assert.Equal(t, "B", next[next[next["A"]]])
}
