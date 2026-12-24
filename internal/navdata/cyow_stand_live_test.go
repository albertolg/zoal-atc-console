//go:build xplane

package navdata_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Ottawa's default scenery draws no taxilanes on its apron. Gates 12 to 16
// were joined to the nearest node, the far end of Bravo 225 metres from Gate
// 16, and the green lights to Gate 16 ran up Bravo past it and came back
// across the apron. That taxilane, unnamed, passes 119 metres from the gate,
// and that is where the gate joins it now.
func TestOttawaGate16JoinsTheTaxilaneBesideIt(t *testing.T) {
	text := readSource(t, liveInstallation(t), "Global Scenery", "Global Airports", "Earth nav data", "apt.dat")
	start := strings.Index(text, " CYOW Ottawa")
	require.Positive(t, start, "CYOW is in the global airports")
	start = strings.LastIndex(text[:start], "\n1 ") + 1
	end := strings.Index(text[start+2:], "\n1 ")
	require.Positive(t, end)
	block := text[start : start+2+end+1]

	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(block, navdata.Source{
		Kind: navdata.KindAirports, Origin: navdata.OriginGlobal, Label: "Global Airports",
	}, airports)
	airport := airports["CYOW"]
	require.NotNil(t, airport)

	surface := airport.Surface
	nodes := map[string]contract.SurfaceNode{}
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	var gate contract.SurfaceNode
	for _, node := range surface.Nodes {
		if node.Kind == contract.SurfaceParking && node.Name == "Gate 16" {
			gate = node
		}
	}
	require.NotEmpty(t, gate.ID, "Gate 16 is on the map")

	var join contract.SurfaceNode
	for _, edge := range surface.Edges {
		if edge.From == gate.ID {
			join = nodes[edge.To]
		}
	}
	require.NotEmpty(t, join.ID)
	gatePosition := gate.Position()
	meters := gatePosition.SurfaceMeters(join.Position())
	assert.Less(t, meters, 130.0, "joined beside the gate, not at the far end of the taxilane")

	assert.Equal(t, contract.SurfaceTaxiway, join.Kind)
	assert.True(t, strings.HasPrefix(join.ID, "j"), "the taxilane is split beside the gate, not joined at its end")
}
