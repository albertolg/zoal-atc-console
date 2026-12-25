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
