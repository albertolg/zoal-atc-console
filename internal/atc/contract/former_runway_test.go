package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A runway the cycle renumbered answers to the number still on the simulator's
// signs, and is only ever named by the one it has now.
func TestARunwayAnswersToTheNumberItHad(t *testing.T) {
	surface := contract.Surface{AirportID: "MMTG", Runways: []contract.Runway{
		{Ends: []contract.RunwayEnd{{Ident: "15", Former: "14"}, {Ident: "33", Former: "32"}}},
		{Ends: []contract.RunwayEnd{{Ident: "07"}, {Ident: "25"}}},
	}}
	for _, name := range []string{"32", "runway 14", "14/32", "33", "15/33"} {
		runway, found := surface.FindRunway(name)
		assert.True(t, found, name)
		assert.Equal(t, "15/33", runway.Name(), name)
	}
	_, found := surface.FindRunway("13")
	assert.False(t, found)
	assert.False(t, surface.Runways[1].Designates(""), "an end with no former number answers to nothing")

	assert.Equal(t, "33", surface.CurrentRunway("32"))
	assert.Equal(t, "33", surface.CurrentRunway("33"))
	assert.Equal(t, "7", surface.CurrentRunway("7"), "a current name comes back as it was said")
	assert.Equal(t, "09", surface.CurrentRunway("09"))
	assert.Equal(t, "", surface.CurrentRunway(""))
}
