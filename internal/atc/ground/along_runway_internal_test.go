package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// poe2267 is a taxi route at Ottawa, as edges of the diagram: south on Echo,
// then along runway 14/32 to Cargo Gate 40.
func poe2267(t *testing.T, field *diagram) []contract.SurfaceEdge {
	t.Helper()
	ids := []string{"n226", "n222", "n227", "n223", "n224", "n225", "n186", "n187", "n188", "n189",
		"n325", "n335", "n334", "n332", "n331", "n330", "n216", "n263", "n158", "n252", "n253", "n254",
		"n255", "n159", "n162", "s6"}
	var path []contract.SurfaceEdge
	for i := 1; i < len(ids); i++ {
		var found bool
		for _, edge := range field.out[ids[i-1]] {
			if edge.To == ids[i] {
				path, found = append(path, edge), true
				break
			}
		}
		require.True(t, found, "%s to %s", ids[i-1], ids[i])
	}
	return path
}

// A leg along runway pavement is named as the runway, not as a taxiway. The
// hold short is where the route enters the runway and needs Tower's approval,
// never the line where it leaves.
func TestALegAlongARunwayIsSaidAsTheRunway(t *testing.T) {
	field := ottawa(t)
	path := poe2267(t, field)

	route, along := field.routeLegs("n226", path)
	assert.Equal(t, []string{"E", "32", "C", "B"}, route, "named by the end it taxis toward, north-west")
	assert.Equal(t, []string{"32"}, along)

	crossing, found := field.firstCrossing("n226", path, "s6")
	require.True(t, found)
	assert.Equal(t, "n225", crossing.ID, "held short where Echo meets the runway")

	// With the entry excluded, the line the route leaves by is not a crossing.
	for i, edge := range path {
		if edge.To == "n225" {
			_, found = field.firstCrossing("n225", path[i+1:], "s6")
			assert.False(t, found, "the hold line at the end of 14/32 is the way off it")
		}
	}

	hold := holdShortFor(field, "n226", path, field.nodes["s6"], "25")
	words := taxiWords("POE2267", place{Label: "Cargo Gate 40"}, route, along, []string{hold}, nil)
	assert.Equal(t, "POE2267, taxi to Cargo Gate 40 via Echo, runway three two, Charlie, Bravo, hold short of runway three two.",
		words.In(contract.LanguageEnglish))

	_, dropped := droppedTaxiways(route,
		"taxi to Cargo Gate 40 via Echo, runway three two, Charlie, Bravo, Porter Air twenty-two sixty-seven")
	assert.False(t, dropped, "read back as said")
	_, dropped = droppedTaxiways(route, "via Echo, Charlie, Bravo, Porter Air twenty-two sixty-seven")
	assert.True(t, dropped, "the runway leg left out is still caught")
}
