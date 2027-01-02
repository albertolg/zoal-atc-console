package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A gate is never a runway, and a phonetic word is its letter: "gate foxtrot 9"
// is Gate F9, not runway 9R.
func TestAGateNamedInPhoneticsIsTheGateNotARunway(t *testing.T) {
	field := newDiagram(contract.Surface{
		AirportID: "LTR",
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "9R", LatitudeDeg: 33.62, LongitudeDeg: -84.45},
			{Ident: "27L", LatitudeDeg: 33.62, LongitudeDeg: -84.40},
		}, WidthFt: 150}},
		Nodes: []contract.SurfaceNode{
			{ID: "h", Kind: contract.SurfaceRunwayHold, Runway: "9R", LatitudeDeg: 33.621, LongitudeDeg: -84.449},
			{ID: "f9", Kind: contract.SurfaceParking, Name: "F9", LatitudeDeg: 33.64, LongitudeDeg: -84.42},
		},
		Edges: []contract.SurfaceEdge{{From: "h", To: "f9", Taxiway: "A"}},
	})

	for _, said := range []string{"gate foxtrot 9", "gate foxtrot niner", "foxtrot niner", "gate F9", "F 9"} {
		goal, found := field.destination(said)
		require.True(t, found, said)
		require.NotEmpty(t, goal.candidates, said)
		assert.Equal(t, "f9", goal.candidates[0].ID, said)
		assert.False(t, goal.place.Runway, said)
	}

	for _, said := range []string{"runway 9R", "9R", "runway 9 right"} {
		goal, found := field.destination(said)
		require.True(t, found, said)
		assert.True(t, goal.place.Runway, "%s is still the runway", said)
	}

	_, found := field.destination("gate 9")
	assert.False(t, found, "a gate the field does not publish is not runway 9R either")
}

// Ground plans a taxi again from the destination it gave before. 1,127 stands at 822 fields are
// named like a runway, as 14B at Boston and 22 at LaGuardia are.
func TestAStandPlannedAgainIsTheStandNotARunway(t *testing.T) {
	stands := []string{"14B", "22", "4", "Gate 31", "F9", "North Ramp"}
	surface := contract.Surface{
		AirportID: "NUM",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{{Ident: "4", LatitudeDeg: 40.77, LongitudeDeg: -73.88}, {Ident: "22", LatitudeDeg: 40.79, LongitudeDeg: -73.87}}, WidthFt: 150},
			{Ends: []contract.RunwayEnd{{Ident: "14", LatitudeDeg: 40.79, LongitudeDeg: -73.88}, {Ident: "32", LatitudeDeg: 40.77, LongitudeDeg: -73.86}}, WidthFt: 150},
			{Ends: []contract.RunwayEnd{{Ident: "13", LatitudeDeg: 40.78, LongitudeDeg: -73.88}, {Ident: "31", LatitudeDeg: 40.77, LongitudeDeg: -73.85}}, WidthFt: 150},
		},
		Nodes: []contract.SurfaceNode{
			{ID: "h4", Kind: contract.SurfaceRunwayHold, Runway: "4", LatitudeDeg: 40.771, LongitudeDeg: -73.881},
			{ID: "h22", Kind: contract.SurfaceRunwayHold, Runway: "22", LatitudeDeg: 40.791, LongitudeDeg: -73.871},
			{ID: "h14", Kind: contract.SurfaceRunwayHold, Runway: "14", LatitudeDeg: 40.791, LongitudeDeg: -73.881},
			{ID: "h31", Kind: contract.SurfaceRunwayHold, Runway: "31", LatitudeDeg: 40.771, LongitudeDeg: -73.851},
		},
	}
	for i, name := range stands {
		surface.Nodes = append(surface.Nodes, contract.SurfaceNode{ID: name, Kind: contract.SurfaceParking, Name: name,
			LatitudeDeg: 40.775 + float64(i)/1000, LongitudeDeg: -73.87})
	}
	field := newDiagram(surface)
	sayAgain := contract.Input{Transcript: &contract.Transcript{Text: "say again", Selection: &contract.Selection{Key: contract.SayAgainKey}}}

	for _, name := range stands {
		again, unheard := taxiAgain(State{Unheard: &UnheardTaxi{Destination: name}}, sayAgain)
		require.True(t, unheard)
		for _, said := range []string{destinationSlot(TaxiInstruction{Destination: name}), slot(again, "destination")} {
			goal, found := field.destination(said)
			require.True(t, found, said)
			assert.False(t, goal.place.Runway, said)
			assert.Equal(t, name, goal.candidates[0].Name, said)
		}
	}
	goal, found := field.destination(destinationSlot(TaxiInstruction{Destination: "22", DestinationRunway: true}))
	require.True(t, found)
	assert.True(t, goal.place.Runway)
}
