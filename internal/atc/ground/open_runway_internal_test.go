package ground

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A way over a runway with no hold line before it is no way: the route goes round it, and
// there is none where nothing goes round.
func TestARunwayWithNoHoldLineIsNotCrossed(t *testing.T) {
	surface := besideAlpha(300, true).surface
	for i := range surface.Nodes {
		if surface.Nodes[i].Kind == contract.SurfaceRunwayHold {
			surface.Nodes[i].Kind, surface.Nodes[i].Runway = contract.SurfaceTaxiway, ""
		}
	}
	field := newDiagram(surface)
	path, _, found := field.route("d", facing{}, []contract.SurfaceNode{field.nodes["e"]}, nil)
	require.True(t, found)
	assert.Equal(t, []string{"d", "a", "b", "c", "e"}, nodeIDs("d", path), "south of the runway")

	_, _, found = field.without("d", "a").route("d", facing{}, []contract.SurfaceNode{field.nodes["e"]}, nil)
	assert.False(t, found)
}

// No route at Denver between its stands and its hold lines is on a runway's pavement
// without having passed one of that runway's hold lines, but for one coming off it.
func TestNoRouteAtDenverIsOnARunwayWithoutAHoldLineBefore(t *testing.T) {
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	field := newDiagram(surface)
	var stands, lines []contract.SurfaceNode
	for i, node := range surface.Nodes {
		switch {
		case node.Kind == contract.SurfaceParking && i%25 == 0:
			stands = append(stands, node)
		case node.Kind == contract.SurfaceRunwayHold && i%5 == 0:
			lines = append(lines, node)
		}
	}
	require.NotEmpty(t, stands)
	require.NotEmpty(t, lines)
	routes := 0
	for _, stand := range stands {
		for _, line := range lines {
			for _, ends := range [][2]contract.SurfaceNode{{stand, line}, {line, stand}} {
				path, _, found := field.route(ends[0].ID, facing{}, ends[1:], nil)
				if !found {
					continue
				}
				routes++
				for _, runway := range surface.Runways {
					assertHeldBefore(t, field, runway, nodeIDs(ends[0].ID, path))
				}
			}
		}
	}
	assert.Greater(t, routes, 100)
}

// assertHeldBefore walks a path in steps of a hundredth of each leg.
func assertHeldBefore(t *testing.T, field *diagram, runway contract.Runway, path []string) {
	t.Helper()
	from, to := runway.Ends[0].Position(), runway.Ends[1].Position()
	held := false
	for i := range path[:len(path)-1] {
		node := field.nodes[path[i]]
		held = held || node.Kind == contract.SurfaceRunwayHold && runway.Designates(node.Runway)
		a, b := field.placeOf(path[i]), field.placeOf(path[i+1])
		for step := range 100 {
			part := float64(step) / 100
			at := geo.Point{
				LatitudeDeg:  a.LatitudeDeg + part*(b.LatitudeDeg-a.LatitudeDeg),
				LongitudeDeg: a.LongitudeDeg + part*(b.LongitudeDeg-a.LongitudeDeg),
			}
			if !held && at.MetersFromSegment(from, to) < runway.WidthFt*0.3048/2 {
				assert.Fail(t, "on a runway with no line before", "%s from %s to %s, %v", runway.Name(), path[i], path[i+1], path)
				return
			}
		}
	}
}
