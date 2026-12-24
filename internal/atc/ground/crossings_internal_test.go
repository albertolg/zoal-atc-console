package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// oneRunway is a runway 15/33 along the meridian, the aircraft west of it, and
// three holds for 15: a full-length one on the far side, reached across the
// runway on Bravo; a full-length one on this side, on Alpha; and an
// intersection a kilometre down on Kilo.
func oneRunway() *diagram {
	node := func(id string, kind contract.SurfaceNodeKind, lat, lon float64) contract.SurfaceNode {
		n := contract.SurfaceNode{ID: id, Kind: kind, LatitudeDeg: lat, LongitudeDeg: lon}
		if kind == contract.SurfaceRunwayHold {
			n.Runway = "15"
		}
		return n
	}
	return newDiagram(contract.Surface{
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "15", LatitudeDeg: 0.010, LongitudeDeg: 0},
			{Ident: "33", LatitudeDeg: -0.010, LongitudeDeg: 0},
		}}},
		Nodes: []contract.SurfaceNode{
			node("gate", contract.SurfaceParking, 0, -0.003),
			node("far", contract.SurfaceRunwayHold, 0.0090, 0.0005),
			node("near", contract.SurfaceRunwayHold, 0.0088, -0.0005),
			node("kilo", contract.SurfaceRunwayHold, 0.0000, -0.0005),
			node("east", contract.SurfaceTaxiway, 0.0050, 0.0020),
		},
		Edges: []contract.SurfaceEdge{
			// Declared first, so a walk that ignores crossings finds it first.
			{From: "gate", To: "east", Taxiway: "B"},
			{From: "east", To: "far", Taxiway: "B"},
			{From: "gate", To: "near", Taxiway: "A"},
			{From: "gate", To: "kilo", Taxiway: "K"},
		},
	})
}

// At Incheon the route to 15L crossed 15R, then 15L at Kilo, and came back to
// it on Delta. A full-length hold on this side of the runway is taken over one
// across it: every crossing is a clearance and an exposure.
func TestAFullLengthHoldOnThisSideBeatsOneAcrossTheRunway(t *testing.T) {
	field := oneRunway()
	destination, ok := field.destination("runway 15")
	require.True(t, ok)
	require.Equal(t, "far", destination.candidates[0].ID, "the far side's hold is nearest the threshold")

	path, arrival, routed := field.route("gate", facing{}, destination.candidates, destination.fromThreshold)
	require.True(t, routed)
	assert.Equal(t, "near", arrival.ID)
	assert.Equal(t, 0, field.crossings(path))
	names, _ := field.routeLegs("gate", path)
	assert.Equal(t, []string{"A"}, names)
}

// An intersection further down is not a full-length departure, and is not
// given unasked even though it crosses nothing.
func TestAnIntersectionIsNotGivenUnasked(t *testing.T) {
	field := oneRunway()
	destination, _ := field.destination("runway 15")
	_, arrival, _ := field.route("gate", facing{}, destination.candidates, destination.fromThreshold)
	assert.NotEqual(t, "kilo", arrival.ID)
}

// Asked for, it is given and said.
func TestAnIntersectionAskedForIsGivenAndSaid(t *testing.T) {
	field := oneRunway()
	destination, ok := field.destination("runway 15 at Kilo")
	require.True(t, ok)
	_, arrival, _ := field.route("gate", facing{}, destination.candidates, destination.fromThreshold)
	assert.Equal(t, "kilo", arrival.ID)
	assert.Equal(t, "runway one five at Kilo", destination.place.spoken().In(contract.LanguageEnglish))
}

func TestAWalkAcrossARunwayCountsAsACrossing(t *testing.T) {
	field := oneRunway()
	path, ok := field.shortest("gate", "far", true, facing{}, false)
	require.True(t, ok)
	assert.Equal(t, 1, field.crossings(path))
}

func TestARequestForAnIntersectionAloneIsRead(t *testing.T) {
	for said, want := range map[string]string{
		"intersection kilo":         "K",
		"Kilo intersection":         "K",
		"at charlie 5":              "C5",
		"intersection charlie five": "C5",
	} {
		taxiway, asked := intersectionOnly(said)
		assert.True(t, asked, said)
		assert.Equal(t, want, taxiway, said)
	}
	_, asked := intersectionOnly("runway 15L")
	assert.False(t, asked)
	_, asked = intersectionOnly("gate 12")
	assert.False(t, asked)
}
