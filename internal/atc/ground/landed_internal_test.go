package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The stand is 22 metres north of the aircraft, and the taxiway points are farther off.
func TestWhereTheTaxiOfAnArrivalBesideAStandBegins(t *testing.T) {
	input := contract.Input{Station: contract.StationView{Facility: "KTST"}}
	input.World.Ownship = contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100, HeadingDeg: 360, OnGround: true}
	arrived := State{Landed: &landing{Facility: "KTST"}}
	stand := contract.SurfaceNode{ID: "stand", Kind: contract.SurfaceParking, Name: "Ramp", LatitudeDeg: 40.0002, LongitudeDeg: -100}
	behind := contract.SurfaceNode{ID: "behind", Kind: contract.SurfaceTaxiway, LatitudeDeg: 39.9995, LongitudeDeg: -100}
	ahead := contract.SurfaceNode{ID: "ahead", Kind: contract.SurfaceTaxiway, LatitudeDeg: 40.001, LongitudeDeg: -100}
	outOfReach := contract.SurfaceNode{ID: "out of reach", Kind: contract.SurfaceTaxiway, LatitudeDeg: 39.997, LongitudeDeg: -100}

	for name, c := range map[string]struct {
		state State
		nodes []contract.SurfaceNode
		to    []contract.SurfaceNode
		want  string
	}{
		"the nearest, also behind it":   {arrived, []contract.SurfaceNode{stand, ahead, behind}, nil, "behind"},
		"ahead, where that is nearer":   {arrived, []contract.SurfaceNode{stand, ahead, outOfReach}, nil, "ahead"},
		"none in reach":                 {arrived, []contract.SurfaceNode{stand, outOfReach}, nil, "stand"},
		"sent to that stand":            {arrived, []contract.SurfaceNode{stand, behind}, []contract.SurfaceNode{stand}, "stand"},
		"a departure, which has parked": {State{}, []contract.SurfaceNode{stand, behind}, nil, "stand"},
	} {
		t.Run(name, func(t *testing.T) {
			field := newDiagram(contract.Surface{AirportID: "KTST", Nodes: c.nodes})
			origin, _, found := field.start(input.World.Ownship)
			require.True(t, found)
			require.Equal(t, "stand", origin.ID)
			assert.Equal(t, c.want, startFor(field, c.state, input, origin, c.to...).ID)
		})
	}
}
