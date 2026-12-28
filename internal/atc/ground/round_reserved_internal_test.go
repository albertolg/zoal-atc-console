package ground

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// metersEastNorth is a place on a field at the equator.
func metersEastNorth(id string, east, north float64) contract.SurfaceNode {
	const metersPerDeg = 111195
	return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: north / metersPerDeg, LongitudeDeg: east / metersPerDeg}
}

// besideAlpha is a field with Alpha straight from a to c, a loop off it this far
// north and back, and, where there is one, a runway across the loop.
func besideAlpha(north float64, runway bool) *diagram {
	surface := contract.Surface{
		Nodes: []contract.SurfaceNode{
			metersEastNorth("a", 0, 0), metersEastNorth("b", 1000, 0), metersEastNorth("c", 2000, 0),
			metersEastNorth("d", 0, north), metersEastNorth("e", 2000, north),
		},
		Edges: []contract.SurfaceEdge{
			{From: "a", To: "b", Taxiway: "A"}, {From: "b", To: "c", Taxiway: "A"},
			{From: "a", To: "d", Taxiway: "D"}, {From: "d", To: "e", Taxiway: "B"}, {From: "e", To: "c", Taxiway: "E"},
		},
	}
	if runway {
		south, up := metersEastNorth("", 1000, 100), metersEastNorth("", 1000, 900)
		surface.Runways = []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "36", LatitudeDeg: south.LatitudeDeg, LongitudeDeg: south.LongitudeDeg},
			{Ident: "18", LatitudeDeg: up.LatitudeDeg, LongitudeDeg: up.LongitudeDeg},
		}, WidthFt: 150}}
		// Its hold lines on Bravo.
		for id, east := range map[string]float64{"west": 900, "east": 1100} {
			line := metersEastNorth(id, east, north)
			line.Kind, line.Runway = contract.SurfaceRunwayHold, "36"
			surface.Nodes = append(surface.Nodes, line)
		}
		surface.Edges[3] = contract.SurfaceEdge{From: "d", To: "west", Taxiway: "B"}
		surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: "west", To: "east", Taxiway: "B"},
			contract.SurfaceEdge{From: "east", To: "e", Taxiway: "B"})
	}
	return newDiagram(surface)
}

func TestAWayRoundIsNeitherMuchLongerNorOverAnotherRunway(t *testing.T) {
	for _, test := range []struct {
		name       string
		north      float64
		runway     bool
		headingDeg float64
		worth      bool
	}{
		{"600 m longer", 300, false, 0, true},
		{"800 m longer", 400, false, 0, false},
		{"over a runway the usual way does not cross", 300, true, 0, false},
		{"turning back to begin it", 300, false, 180, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := besideAlpha(test.north, test.runway)
			origin := field.nodes["a"]
			at := facing{known: true, at: origin.Position(), headingDeg: test.headingDeg}
			// Somebody has the far half of Alpha the other way.
			coming := contract.ZonesAlong("KXXX", "coming", "taxi", time.Time{}, []string{"c", "b"})
			to := target{candidates: []contract.SurfaceNode{field.nodes["c"]}}
			round, _, found := field.goingRound(coming).route("a", facing{}, to.candidates, nil)
			require.True(t, found)
			by := []string{"a", "d", "e", "c"}
			if test.runway {
				by = []string{"a", "d", "west", "east", "e", "c"}
			}
			require.Equal(t, by, nodeIDs("a", round))
			assert.Equal(t, test.worth, field.worthGoingRound("a", at, to, round))
		})
	}
}

// Pavement held by another flight is closed against it, and open the way it goes.
func TestAWayRoundMayFollowTheAircraftItGoesRound(t *testing.T) {
	field := besideAlpha(300, false).goingRound(contract.ZonesAlong("KXXX", "ahead", "taxi", time.Time{}, []string{"a", "b", "c"}))
	assert.False(t, field.refuses("", "a", "b"))
	assert.False(t, field.refuses("a", "b", "c"))
	assert.True(t, field.refuses("", "c", "b"))
	assert.True(t, field.refuses("c", "b", "a"))
}

// There is room beside an aircraft standing 49 metres from the centreline for two
// narrow-bodies, and not where one of them is a 777.
func TestAWayRoundLeavesRoomBetweenTheWings(t *testing.T) {
	spans := map[string]float64{"B738": 117.4, "B77W": 212.6}
	m := &Module{sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		span, known := spans[designator]
		return contract.AircraftSize{WingspanFt: span}, known
	})}
	for designator, closed := range map[string]int{"B738": 0, "B77W": 1} {
		beside := metersEastNorth("", 500, 49)
		input := contract.Input{World: contract.WorldView{
			Ownship: contract.AircraftState{OnGround: true, AircraftType: "B738"},
			Tracks: []contract.Track{{ID: "standing", FlightID: "standing", AircraftType: designator, OnGround: true,
				Motion: contract.MotionStopped, LatitudeDeg: beside.LatitudeDeg, LongitudeDeg: beside.LongitudeDeg}},
		}}
		assert.Len(t, m.standingBy(t.Context(), besideAlpha(300, false), input, []string{"a", "b", "c"}), closed, designator)
	}
}
