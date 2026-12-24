package ground

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// N88CH was taxiing east along San Diego's Bravo to hold short of 27 at Bravo
// one when the field turned to 09 on 1 December. Ground sent it "runway
// change, taxi to runway zero niner via Bravo, Bravo one": the same hold, at
// the far end of 09, because the first routes tried are those ahead of the
// aircraft and the only holds ahead were that end's. Tower lined it up there
// and it took off on 09 from the 27 threshold. A route that leaves the way the
// aircraft points is preferred among full-length entries, never over them.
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

// A field whose only way to the runway is the far end still gets that.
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

// Holding short of 27 at the far end when the field turns is not a departure
// from 09 there either.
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

// N88CH's own case on San Diego's diagram as the console builds it: on Bravo
// 17 m past n247 at 00:07:07, facing east, sent to 09. Main sent it via
// Bravo, Bravo one to n220, 2,800 m down 09.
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
