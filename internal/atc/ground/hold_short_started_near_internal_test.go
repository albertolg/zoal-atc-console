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

// A route may start so near a runway that every point before its hold line is
// close to the pavement. If the route crosses the runway, that line is still a
// hold short and not one the aircraft is leaving by.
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

	// Across the runway, at the far line or still on the pavement on the way
	// off, only the departure runway is ahead.
	for _, start := range []int{4, 5, 6, 7} {
		across := edgesOf(t, field, toNineteen[start:]...)
		assert.Equal(t, "19", holdShortFor(field, toNineteen[start], across, arrival, "19"), toNineteen[start])
	}
}

// A route that leaves one runway's line and meets that runway again much later,
// along another runway, is not held where it started.
func TestARouteLeavingALineIsNotHeldAtIt(t *testing.T) {
	field := ottawa(t)
	path := poe2267(t, field)
	assert.Equal(t, "32", holdShortFor(field, "n226", path, field.nodes["s6"], "25"))
}

// holdShortFor is the first runway a route is held short of.
func holdShortFor(field *diagram, origin string, path []contract.SurfaceEdge, arrival contract.SurfaceNode, flow string) string {
	return field.holdPoints(nodeIDs(origin, path), arrival, flow)[0].Runway
}
