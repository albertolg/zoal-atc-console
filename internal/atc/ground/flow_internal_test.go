package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// torontoLike is two parallels running 150°/330° and a runway across them,
// laid out the way CYYZ's are: 15L/33R, 15R/33L, and 06L/24R.
func torontoLike() *diagram {
	return newDiagram(contract.Surface{
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "15L", LatitudeDeg: 43.700, LongitudeDeg: -79.640},
				{Ident: "33R", LatitudeDeg: 43.675, LongitudeDeg: -79.618},
			}},
			{Ends: []contract.RunwayEnd{
				{Ident: "15R", LatitudeDeg: 43.705, LongitudeDeg: -79.630},
				{Ident: "33L", LatitudeDeg: 43.680, LongitudeDeg: -79.608},
			}},
			{Ends: []contract.RunwayEnd{
				{Ident: "06L", LatitudeDeg: 43.670, LongitudeDeg: -79.640},
				{Ident: "24R", LatitudeDeg: 43.685, LongitudeDeg: -79.590},
			}},
		},
	})
}

// G64: taxiing for 15L across the other parallel, the pilot was told to hold
// short of "33L", the end the diagram's hold line happened to be nearest.
func TestACrossedParallelIsNamedByTheEndTheFlowUses(t *testing.T) {
	field := torontoLike()
	assert.Equal(t, "15R", field.flowEnd("33L", "15L"))
	assert.Equal(t, "15R", field.flowEnd("15R", "15L"))
	assert.Equal(t, "33L", field.flowEnd("15R", "33R"), "a north flow names the other end")
	assert.Equal(t, "15L", field.flowEnd("33R", "15L"), "the destination's own hold is its departure end")
}

func TestARunwayAcrossTheFlowKeepsItsName(t *testing.T) {
	field := torontoLike()
	assert.Equal(t, "24R", field.flowEnd("24R", "15L"))
	assert.Equal(t, "33L", field.flowEnd("33L", ""), "no flow, no opinion")
	assert.Equal(t, "33L", field.flowEnd("33L", "15L/33R"), "a pavement is no direction")
}

func TestBothSidesOfACrossedRunwayAreOnePavement(t *testing.T) {
	field := torontoLike()
	assert.True(t, samePavement(field, "33L", "15R"))
	assert.False(t, samePavement(field, "33L", "33R"))
}
