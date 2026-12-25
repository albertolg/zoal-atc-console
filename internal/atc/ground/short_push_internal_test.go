package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// LYM5745's push off Gate F12 at a simulated O'Hare ended 30 metres from the stand.
// Ground took it to be on the stand still, never expected its taxi request, and it
// blocked the alley for the rest of the run. The positions are its own.
func TestAPushThatEndsNearItsStandIsOver(t *testing.T) {
	field := newDiagram(contract.Surface{Nodes: []contract.SurfaceNode{
		{ID: "s90", Kind: contract.SurfaceParking, Name: "Terminal 2 Gate F12", LatitudeDeg: 41.974315, LongitudeDeg: -87.906545},
		{ID: "n194", Kind: contract.SurfaceTaxiway, Name: "", LatitudeDeg: 41.974189, LongitudeDeg: -87.907242},
		{ID: "j69", Kind: contract.SurfaceTaxiway, Name: "", LatitudeDeg: 41.97399689849906, LongitudeDeg: -87.90794199249754},
	}, Edges: []contract.SurfaceEdge{{From: "s90", To: "n194"}, {From: "n194", To: "j69"}}})
	start := geo.At(41.974315, -87.906545)
	approval := PushbackApproval{Stand: "Terminal 2 Gate F12", Path: []string{"s90", "n194", "j69"}, Approved: true, From: &start}
	at := func(latitude, longitude float64) contract.AircraftState {
		return contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude, OnGround: true}
	}

	assert.True(t, pushing(field, approval, at(41.974315, -87.906545)), "the tug is being connected")
	assert.False(t, pushing(field, approval, at(41.974282, -87.906902)), "pushed, and stopped")
}
