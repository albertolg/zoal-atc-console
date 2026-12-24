package ground

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func washington(t *testing.T) *diagram {
	t.Helper()
	body, err := os.ReadFile("testdata/kdca_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return newDiagram(surface)
}

func edgesOf(t *testing.T, field *diagram, ids ...string) []contract.SurfaceEdge {
	t.Helper()
	var path []contract.SurfaceEdge
	for i := 1; i < len(ids); i++ {
		found := false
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

// Out of Washington National on 17 December NER12 was pushed back to 105
// metres from 15/33 and taxied to 19 on Kilo and Sierra, across it. Everything
// its route passed before the 15 hold line was inside 120 metres of the
// runway, so the line was taken for one it was leaving by: it was told only
// "hold short of runway one niner" and crossed 15 with no clearance (G93).
func TestARouteStartedNearARunwayIsHeldShortOfItWhenItCrosses(t *testing.T) {
	field := washington(t)
	toNineteen := []string{"n147", "n128", "n131", "n129", "n127", "n132", "n130", "n126", "n155", "n156"}
	arrival := field.nodes["n156"]
	require.Equal(t, "19", arrival.Runway)

	path := edgesOf(t, field, toNineteen...)
	crossing, found := field.firstCrossing("n147", path, "n156")
	require.True(t, found)
	assert.Equal(t, "n131", crossing.ID, "the line before the runway")
	assert.Equal(t, "15", holdShortFor(field, "n147", path, arrival, "19"))

	// Standing at the line already, it is still held at it.
	at := edgesOf(t, field, toNineteen[2:]...)
	assert.Equal(t, "15", holdShortFor(field, "n131", at, arrival, "19"))

	// Across, at the line on the far side, and on the pavement on the way
	// off: nothing ahead but the departure runway.
	for _, start := range []int{4, 5, 6, 7} {
		across := edgesOf(t, field, toNineteen[start:]...)
		assert.Equal(t, "19", holdShortFor(field, toNineteen[start], across, arrival, "19"), toNineteen[start])
	}
}

// A route that leaves one runway's line and meets that runway again much
// later, along another runway, is not held where it started. At Ottawa
// POE2267 stood by the 25 line and went south, away from it.
func TestARouteLeavingALineIsNotHeldAtIt(t *testing.T) {
	field := ottawa(t)
	path := poe2267(t, field)
	assert.Equal(t, "32", holdShortFor(field, "n226", path, field.nodes["s6"], "25"))
}
