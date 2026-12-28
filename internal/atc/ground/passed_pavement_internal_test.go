package ground

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// hairpin is a route that comes back beside itself: 400 metres north, 40 east, and
// 400 south again.
func hairpin() (*diagram, []string) {
	origin := geo.At(41.97, -87.9)
	surface := contract.Surface{AirportID: "PIN"}
	path := []string{"a", "b", "c", "d"}
	for i, metres := range [][2]float64{{0, 0}, {0, 400}, {40, 400}, {40, 0}} {
		at := offset(origin, metres[0], metres[1])
		surface.Nodes = append(surface.Nodes, contract.SurfaceNode{ID: path[i], Kind: contract.SurfaceTaxiway,
			LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg})
		if i > 0 {
			surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: path[i-1], To: path[i], Taxiway: "A"})
		}
	}
	return newDiagram(surface), path
}

func offset(from geo.Point, east, north float64) geo.Point {
	const metersPerNM = 1852
	at := from.Destination(0, north/metersPerNM)
	return at.Destination(90, east/metersPerNM)
}

func standing(at geo.Point) contract.AircraftState {
	return contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, OnGround: true}
}

// How far an aircraft has got is the place it is at, or the last one it passed. Between two parts of its route, or off it, that is not known.
func TestHowFarAnAircraftHasGotOnItsRoute(t *testing.T) {
	field, path := hairpin()
	origin := geo.At(41.97, -87.9)
	for name, test := range map[string]struct {
		east, north float64
		here        int
		known       bool
	}{
		"at the start":                {0, 0, 0, true},
		"halfway up the first leg":    {-5, 200, 0, true},
		"at the corner":               {0, 390, 1, true},
		"halfway down the last leg":   {45, 200, 2, true},
		"between the two legs":        {20, 200, 0, false},
		"off to the side":             {-60, 200, 0, false},
		"beyond the end of the route": {40, -80, 0, false},
		"short of where the route is": {0, -80, 0, false},
		"at the end":                  {40, 0, 3, true},
	} {
		t.Run(name, func(t *testing.T) {
			here, known := progressAlong(field, standing(offset(origin, test.east, test.north)), path)
			assert.Equal(t, test.known, known)
			assert.Equal(t, test.here, here)
		})
	}
}

// holding is a shared authority where one flight holds these zones.
type holding struct {
	contract.SurfaceZones
	zones []contract.SurfaceZone
}

func (h *holding) Held(context.Context, string, string) ([]contract.SurfaceZone, error) {
	return h.zones, nil
}

// What is still to be taxied, for an aircraft that is off its route, begins where
// what it holds does: before that is what it was seen to pass.
func TestTheWayOnFromOffTheRouteBeginsAtWhatIsStillHeld(t *testing.T) {
	field, path := hairpin()
	off := contract.Input{World: contract.WorldView{Ownship: standing(offset(geo.At(41.97, -87.9), -60, 200))}}
	for name, test := range map[string]struct {
		held []string
		want []string
	}{
		"nothing passed": {path, path},
		"one passed":     {path[1:], path[1:]},
		"nothing held":   {nil, path},
	} {
		t.Run(name, func(t *testing.T) {
			m := &Module{zones: &holding{zones: contract.ZonesAlong("PIN", "", "taxi", time.Time{}, test.held)}}
			assert.Equal(t, test.want, m.wayOn(t.Context(), field, off, path))
		})
	}
	on := off
	on.World.Ownship = standing(offset(geo.At(41.97, -87.9), 45, 200))
	m := &Module{zones: &holding{}}
	require.Equal(t, path[1:], m.wayOn(t.Context(), field, on, path), "and where it is, for one on it")
}
