package ground

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A route that leaves the way the aircraft points is preferred among
// full-length entries, never over them. An aircraft facing the far end of its
// departure runway is still sent to the threshold.
func TestAFullLengthEntryBehindBeatsTheFarEndAhead(t *testing.T) {
	node := func(id string, kind contract.SurfaceNodeKind, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, LatitudeDeg: 0.001, LongitudeDeg: lon, Runway: "09"}
	}
	threshold := node("b10", contract.SurfaceRunwayHold, 0)
	farEnd := node("b1", contract.SurfaceRunwayHold, 0.025)
	surface := contract.Surface{
		Nodes: []contract.SurfaceNode{threshold, node("w", contract.SurfaceTaxiway, 0.005),
			node("s", contract.SurfaceTaxiway, 0.015), farEnd},
		Edges: []contract.SurfaceEdge{
			{From: "s", To: "w", Taxiway: "B"}, {From: "w", To: "b10", Taxiway: "B10"},
			{From: "s", To: "b1", Taxiway: "B1"},
		},
	}
	field := newDiagram(surface)
	// On Bravo facing east, toward the far end.
	ownship := contract.AircraftState{LatitudeDeg: 0.001, LongitudeDeg: 0.015, HeadingDeg: 90, OnGround: true}
	_, chosen, found := field.route("s", facingOf(ownship, field.nodes["s"]),
		[]contract.SurfaceNode{threshold, farEnd}, []float64{60, 2760})
	require.True(t, found)
	assert.Equal(t, "b10", chosen.ID, "the full-length entry, turning round to reach it")
}

// Where the far end is the only reachable hold, it is given.
func TestTheFarEndIsTakenWhereNothingElseReaches(t *testing.T) {
	node := func(id string, kind contract.SurfaceNodeKind, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, LatitudeDeg: 0.001, LongitudeDeg: lon, Runway: "09"}
	}
	threshold := node("b10", contract.SurfaceRunwayHold, 0)
	farEnd := node("b1", contract.SurfaceRunwayHold, 0.025)
	field := newDiagram(contract.Surface{
		Nodes: []contract.SurfaceNode{threshold, node("s", contract.SurfaceTaxiway, 0.015), farEnd},
		Edges: []contract.SurfaceEdge{{From: "s", To: "b1", Taxiway: "B1"}},
	})
	ownship := contract.AircraftState{LatitudeDeg: 0.001, LongitudeDeg: 0.015, HeadingDeg: 90, OnGround: true}
	_, chosen, found := field.route("s", facingOf(ownship, field.nodes["s"]),
		[]contract.SurfaceNode{threshold, farEnd}, []float64{60, 2760})
	require.True(t, found)
	assert.Equal(t, "b1", chosen.ID)
}

// Traffic on the way to the threshold is waited for. The far end is not given instead.
func TestTheFarEndIsNotTakenRoundTraffic(t *testing.T) {
	node := func(id string, kind contract.SurfaceNodeKind, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, LatitudeDeg: 0.001, LongitudeDeg: lon, Runway: "09"}
	}
	threshold := node("b10", contract.SurfaceRunwayHold, 0)
	farEnd := node("b1", contract.SurfaceRunwayHold, 0.025)
	field := newDiagram(contract.Surface{
		Nodes: []contract.SurfaceNode{threshold, node("s", contract.SurfaceTaxiway, 0.015), farEnd},
		Edges: []contract.SurfaceEdge{{From: "s", To: "b10", Taxiway: "B"}, {From: "s", To: "b1", Taxiway: "B1"}},
	})
	_, _, found := field.avoiding([]geo.Point{{LatitudeDeg: 0.001, LongitudeDeg: 0.007}}).
		route("s", facing{}, []contract.SurfaceNode{threshold, farEnd}, []float64{60, 2760})
	assert.False(t, found)
}

// Holding short at the far end of the runway is not being at the departure
// hold.
func TestHoldingShortAtTheFarEndIsNotTheDeparture(t *testing.T) {
	node := func(id string, kind contract.SurfaceNodeKind, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, LatitudeDeg: 0.001, LongitudeDeg: lon, Runway: "09"}
	}
	threshold := node("b10", contract.SurfaceRunwayHold, 0)
	farEnd := node("b1", contract.SurfaceRunwayHold, 0.025)
	field := newDiagram(contract.Surface{
		Nodes: []contract.SurfaceNode{threshold, node("w", contract.SurfaceTaxiway, 0.012), farEnd},
		Edges: []contract.SurfaceEdge{
			{From: "b1", To: "w", Taxiway: "B"}, {From: "w", To: "b10", Taxiway: "B"},
		},
	})
	ownship := contract.AircraftState{LatitudeDeg: 0.001, LongitudeDeg: 0.025, HeadingDeg: 180, OnGround: true}
	path, chosen, found := field.route("b1", facingOf(ownship, field.nodes["b1"]),
		[]contract.SurfaceNode{threshold, farEnd}, []float64{60, 2760})
	require.True(t, found)
	assert.Equal(t, "b10", chosen.ID)
	assert.NotEmpty(t, path)
}

// The same rule on San Diego's real diagram: on Bravo facing east, sent to 09.
func TestN88CHIsSentToTheThresholdOf09(t *testing.T) {
	body, err := os.ReadFile("testdata/ksan_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	field := newDiagram(surface)
	ownship := contract.AircraftState{LatitudeDeg: 32.73133, LongitudeDeg: -117.18471, HeadingDeg: 107, OnGround: true}
	origin, _, found := field.nearest(ownship)
	require.True(t, found)
	goal, found := field.destination("runway 9")
	require.True(t, found)
	path, chosen, routed := field.route(origin.ID, facingOf(ownship, origin), goal.candidates, goal.fromThreshold)
	require.True(t, routed)
	require.NotEmpty(t, path)
	runway, _ := surface.FindRunway("9")
	end, _ := namedEnd(runway, "9")
	endPosition := end.Position()
	assert.Less(t, endPosition.SurfaceMeters(chosen.Position()), 300.0,
		"a full-length entry to 09, not %s %.0f m down it", chosen.ID, endPosition.SurfaceMeters(chosen.Position()))
}
