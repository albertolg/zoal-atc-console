package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// JZA837 read back its route word for word and was told "negative" eighty
// times: "runway zero six right" ended the route at "six" (G89).
func TestARunwaysSideIsPartOfTheRouteReadBack(t *testing.T) {
	route := []string{"D4", "06R", "D1", "D2", "24R", "C4", "F", "FA"}
	heard, dropped := droppedTaxiways(route, "traffic ahead, new route, taxi to Gate 531 via Delta four, runway zero six right, "+
		"Delta one, Delta two, runway two four right, Charlie four, Foxtrot, Foxtrot Alpha, holding short of runway two four right, Jazz eight thirty-seven")
	assert.Equal(t, "D406RD1D224RC4FFA", heard)
	assert.False(t, dropped)

	_, dropped = droppedTaxiways([]string{"D4", "06R", "D1"}, "via Delta four, runway zero six right, holding short")
	assert.True(t, dropped, "a taxiway really left out is still caught")
}

// A route round traffic never runs along a runway (G89).
func TestARouteRoundTrafficIsOnTaxiwaysOrNone(t *testing.T) {
	node := func(id string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	surface := contract.Surface{
		AirportID: "RWY",
		Nodes: []contract.SurfaceNode{
			node("a", 45.0000, -75.0000), node("b", 45.0000, -74.9980), node("c", 45.0000, -74.9960),
			node("r1", 44.9990, -75.0000), node("r2", 44.9990, -74.9960),
		},
		Edges: []contract.SurfaceEdge{
			{From: "a", To: "b", Taxiway: "A"}, {From: "b", To: "c", Taxiway: "A"},
			{From: "a", To: "r1", Taxiway: "B"}, {From: "r1", To: "r2", Taxiway: "09/27", OnRunway: true},
			{From: "r2", To: "c", Taxiway: "C"},
		},
	}
	field := newDiagram(surface)
	target := []contract.SurfaceNode{field.nodes["c"]}

	plain, _, found := field.route("a", facing{}, target, nil)
	assert.True(t, found)
	assert.Equal(t, "A", plain[0].Taxiway, "on the taxiway when it is clear")

	b := field.nodes["b"]
	blocked := field.avoiding([]geo.Point{b.Position()})
	_, _, found = blocked.route("a", facing{}, target, nil)
	assert.False(t, found, "not round the traffic along the runway")

	open, _, found := newDiagram(contract.Surface{AirportID: "RWY", Nodes: surface.Nodes, Edges: surface.Edges[2:]}).
		route("a", facing{}, target, nil)
	assert.True(t, found, "an ordinary taxi still uses a runway when nothing else goes there")
	assert.Len(t, open, 3)
}

// Whatever the letters make of it, a route read back word for word has no
// taxiway missing (G89).
func TestARouteReadBackWordForWordIsNeverADroppedTaxiway(t *testing.T) {
	said := "JZA837, negative. traffic ahead, new route, taxi to Gate 531 via Delta four, runway zero six right, Delta one, hold short of runway two four right."
	assert.True(t, repeatsRoute(said, "via Delta four, runway zero six right, Delta one, holding short of runway two four right, Jazz eight thirty-seven"))
	assert.False(t, repeatsRoute(said, "via Delta four, Delta one, holding short of runway two four right"))
	assert.False(t, repeatsRoute("JZA837, hold position.", "holding position"))
}
