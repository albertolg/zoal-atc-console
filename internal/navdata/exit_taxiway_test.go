package navdata

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// realOttawa is CYOW as the console builds it from X-Plane's global apt.dat.
type realOttawa struct{ surface contract.Surface }

func (o *realOttawa) Airport(_ context.Context, icao string) (*Airport, bool, error) {
	if icao != "CYOW" {
		return nil, false, nil
	}
	return &Airport{ICAO: "CYOW", ElevationFt: 374, LatitudeDeg: 45.32, LongitudeDeg: -75.67, Surface: o.surface}, true, nil
}
func (*realOttawa) Fix(context.Context, string, float64, float64) (Fix, bool, error) {
	return Fix{}, false, nil
}
func (*realOttawa) Variation(context.Context, float64, float64) (float64, bool, error) {
	return -13, true, nil
}

// POE2267 landed on Ottawa's 25 on 29 November and turned off onto Echo,
// which leaves the runway at 127. The exit ran on square off the runway, at
// 146, and stopped the aircraft 35 metres off Echo's centreline: too far to
// join the taxi route Ground then gave it, so it turned round on the spot to
// reach the start. The exit goes on along Echo.
func TestAnExitGoesOnAlongTheTaxiway(t *testing.T) {
	body, err := os.ReadFile("testdata/cyow_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	nodes := map[string]contract.SurfaceNode{}
	for _, node := range surface.Nodes {
		nodes[node.ID] = node
	}
	at := func(id string) motion.Point { return motion.At(nodes[id].LatitudeDeg, nodes[id].LongitudeDeg) }

	// Rolling out on 25, 300 metres short of abeam Echo's hold.
	end25, end07 := motion.At(45.3250742, -75.6451207), motion.At(45.3133022, -75.6712897)
	course := motion.BearingDeg(end25, end07)
	abeamEcho := motion.Destination(end25, course, motion.AlongTrackNM(end25, end07, at("n226")))
	rolling := motion.Destination(abeamEcho, course+180, 300/motion.MetresPerNM)

	route := NewPlaces(&realOttawa{surface}).Exit("CYOW", "25", rolling, course)
	require.GreaterOrEqual(t, len(route), 3)
	assert.Equal(t, at("n226"), route[1], "off at Echo's hold line")

	stop := route[len(route)-1]
	echo := math.Abs(motion.CrossTrackNM(at("n226"), at("n222"), stop)) * motion.MetresPerNM
	assert.Less(t, echo, 1.0, "stopped on Echo's centreline, not %.0f m off it", echo)
	travelled := 0.0
	for i := 2; i < len(route); i++ {
		travelled += motion.DistanceNM(route[i-1], route[i]) * motion.MetresPerNM
	}
	assert.InDelta(t, exitBeyondM, travelled, 1, "as far past the hold as before")
	assert.Greater(t, math.Abs(motion.CrossTrackNM(end25, end07, stop)), math.Abs(motion.CrossTrackNM(end25, end07, route[1])),
		"further off the runway than the hold line")
}

// realMontreal is the part of CYUL around 24R's B2 and B3 turn-offs, as the
// console builds it from X-Plane's global apt.dat.
type realMontreal struct{ surface contract.Surface }

func (m *realMontreal) Airport(_ context.Context, icao string) (*Airport, bool, error) {
	if icao != "CYUL" {
		return nil, false, nil
	}
	return &Airport{ICAO: "CYUL", ElevationFt: 118, LatitudeDeg: 45.47, LongitudeDeg: -73.74, Surface: m.surface}, true, nil
}
func (*realMontreal) Fix(context.Context, string, float64, float64) (Fix, bool, error) {
	return Fix{}, false, nil
}
func (*realMontreal) Variation(context.Context, float64, float64) (float64, bool, error) {
	return -14, true, nil
}

// ACA418 landed on Montreal's 24R on 29 November and slowed to exit speed
// just past where B2 leaves the runway. B2's hold is 150 metres further down
// than that, so the hold was still ahead: the exit rolled on to abeam it and
// crossed the grass between the runway and B2 to reach it. An exit is where
// its taxiway leaves the runway, and the route drives the taxiway.
func TestAnExitLeavesTheRunwayWhereItsTaxiwayDoes(t *testing.T) {
	body, err := os.ReadFile("testdata/cyul_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	nodes := map[motion.Point]contract.SurfaceNode{}
	byID := map[string]contract.SurfaceNode{}
	for _, node := range surface.Nodes {
		nodes[motion.At(node.LatitudeDeg, node.LongitudeDeg)] = node
		byID[node.ID] = node
	}
	drawn := map[[2]string]bool{}
	for _, edge := range surface.Edges {
		drawn[[2]string{edge.From, edge.To}] = true
		if !edge.OneWay {
			drawn[[2]string{edge.To, edge.From}] = true
		}
	}
	end06L, end24R := motion.At(45.461052, -73.764964), motion.At(45.483281, -73.735913)
	course := motion.BearingDeg(end24R, end06L)
	places := NewPlaces(&realMontreal{surface})

	// Where ACA418 slowed, past B2's junction (n247).
	slowed := motion.At(45.47185, -73.75086)
	route := places.Exit("CYUL", "24R", slowed, course)
	require.NotEmpty(t, route)
	nose := motion.Destination(slowed, course, 1)
	for _, p := range route {
		assert.GreaterOrEqual(t, motion.AlongTrackNM(slowed, nose, p)*motion.MetresPerNM, exitAheadM,
			"nothing on the route is behind the aircraft: %v", p)
	}
	assert.NotContains(t, route, motion.At(byID["n220"].LatitudeDeg, byID["n220"].LongitudeDeg), "not B2, whose taxiway is behind")
	assertDriven(t, route, nodes, drawn)

	// Rolling 300 metres short of B2's junction, it is B2, driven along B2.
	junction := motion.At(byID["n247"].LatitudeDeg, byID["n247"].LongitudeDeg)
	short := motion.Destination(junction, course+180, 300/motion.MetresPerNM)
	route = places.Exit("CYUL", "24R", short, course)
	require.GreaterOrEqual(t, len(route), 3)
	assert.Equal(t, junction, route[0], "off the runway where B2 leaves it")
	assert.Contains(t, route, motion.At(byID["n220"].LatitudeDeg, byID["n220"].LongitudeDeg), "to B2's hold")
	assertDriven(t, route, nodes, drawn)
}

// assertDriven holds every leg of an exit route to the diagram: each leg
// between two of its nodes is an edge it draws. The last point, partway along
// a taxiway past the hold, is the one that is not a node.
func assertDriven(t *testing.T, route []motion.Point, nodes map[motion.Point]contract.SurfaceNode, drawn map[[2]string]bool) {
	t.Helper()
	for i := 1; i < len(route)-1; i++ {
		from, okFrom := nodes[route[i-1]]
		to, okTo := nodes[route[i]]
		require.True(t, okFrom && okTo, "leg %d runs between diagram nodes: %v -> %v", i, route[i-1], route[i])
		assert.True(t, drawn[[2]string{from.ID, to.ID}], "leg %s -> %s is a drawn taxiway", from.ID, to.ID)
	}
}
