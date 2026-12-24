package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// apt.dat names most of a field and not all of it. At CYYZ the place traffic
// held DAL114 at was a node with no name, and Ground said "hold position,
// traffic on n448" — the diagram's key, which means nothing on the radio.
func TestAPlaceIsNeverSaidAsItsIdentifier(t *testing.T) {
	field := newDiagram(contract.Surface{
		Nodes: []contract.SurfaceNode{
			{ID: "n447", Name: "B"}, {ID: "n448"}, {ID: "n449", Name: "B"},
			{ID: "n500"}, {ID: "n501"}, {ID: "n600"},
		},
		Edges: []contract.SurfaceEdge{
			{From: "n447", To: "n448", Taxiway: "B"},
			{From: "n448", To: "n449", Taxiway: "B"},
			// A junction of two taxiways.
			{From: "n500", To: "n447", Taxiway: "A"},
			{From: "n500", To: "n449", Taxiway: "B"},
			// A stretch the field never named.
			{From: "n501", To: "n600", Taxiway: ""},
		},
	})

	assert.Equal(t, "B", placeName(field, field.nodes["n448"]), "on Bravo, and nothing else")
	assert.Empty(t, placeName(field, field.nodes["n500"]), "on two taxiways is on neither by name")
	assert.Empty(t, placeName(field, field.nodes["n501"]), "an unnamed stretch has no name to say")
	assert.Equal(t, "B", placeName(field, field.nodes["n447"]), "a named place keeps its name")
	assert.Empty(t, placeName(nil, contract.SurfaceNode{ID: "n448"}))
}

// A chart writes "Gate 08"; a pilot says "gate 8" (#1101).
func TestAStandsLeadingZeroIsNotPartOfItsNumber(t *testing.T) {
	assert.Equal(t, normalizeParking("Gate 08"), normalizeParking("gate 8"))
	assert.Equal(t, normalizeParking("Stand A01"), normalizeParking("stand a1"))
	assert.Equal(t, "10", normalizeParking("Gate 10"))
	assert.Equal(t, "0", normalizeParking("gate 0"))
}
