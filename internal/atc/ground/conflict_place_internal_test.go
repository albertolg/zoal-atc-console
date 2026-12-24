package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A junction belongs to no one taxiway, and Atlanta's diagram has no names on
// its nodes: DAL1237 was held twice with "hold position, traffic" because every
// conflict was one. The taxiway the other aircraft is coming along is the one
// the pilot should look down.
func TestAJunctionIsNamedByTheTaxiwayTheTrafficIsOn(t *testing.T) {
	field := newDiagram(contract.Surface{
		AirportID: "JCT",
		Nodes: []contract.SurfaceNode{
			{ID: "w", Kind: contract.SurfaceTaxiway, LatitudeDeg: 33.6, LongitudeDeg: -84.41},
			{ID: "x", Kind: contract.SurfaceTaxiway, LatitudeDeg: 33.6, LongitudeDeg: -84.40},
			{ID: "e", Kind: contract.SurfaceTaxiway, LatitudeDeg: 33.6, LongitudeDeg: -84.39},
			{ID: "n", Kind: contract.SurfaceTaxiway, LatitudeDeg: 33.61, LongitudeDeg: -84.40},
		},
		Edges: []contract.SurfaceEdge{
			{From: "w", To: "x", Taxiway: "R"},
			{From: "x", To: "e", Taxiway: "R"},
			{From: "n", To: "x", Taxiway: "R3"},
		},
	})

	coming := contract.Intersection("JCT", "other", "n", "x", "e")
	assert.Equal(t, "R3", conflictPlace(field, coming), "the taxiway it is coming along")

	segment := contract.Segment("JCT", "other", "e", "x")
	assert.Equal(t, "R", conflictPlace(field, segment))

	unnamed := contract.Intersection("JCT", "other", "q", "x", "z")
	assert.Equal(t, "", conflictPlace(field, unnamed))
	assert.Equal(t, "R3", conflictsPlace(field, []contract.SurfaceZone{unnamed, coming}),
		"the first conflict that can be named")
}
