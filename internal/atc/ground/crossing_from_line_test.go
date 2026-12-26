package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareFoxtrot is where arrivals on 27C at O'Hare come off on Echo two, go west on
// Echo and come back over the runway on Foxtrot Foxtrot. The places, names and
// identifiers are the global scenery's, less the stand.
func ohareFoxtrot() contract.Surface {
	node := func(id string, kind contract.SurfaceNodeKind, runway string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	stand := node("s324", contract.SurfaceParking, "", 41.9905, -87.924089)
	stand.Name = "Gate 1"
	return contract.Surface{
		AirportID: "KORD",
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "9C", LatitudeDeg: 41.9883034, LongitudeDeg: -87.9315687},
			{Ident: "27C", LatitudeDeg: 41.9883095, LongitudeDeg: -87.8902418},
		}, WidthFt: 200}},
		Nodes: []contract.SurfaceNode{
			node("n391", contract.SurfaceRunwayHold, "27C", 41.987474, -87.915818),
			node("n390", contract.SurfaceTaxiway, "", 41.987223, -87.916377),
			node("n489", contract.SurfaceTaxiway, "", 41.986793, -87.916381),
			node("n485", contract.SurfaceTaxiway, "", 41.986791, -87.924086),
			node("n411", contract.SurfaceRunwayHold, "27C", 41.987473, -87.924084),
			node("n752", contract.SurfaceTaxiway, "", 41.988303, -87.924086),
			node("n410", contract.SurfaceRunwayHold, "27C", 41.98913, -87.924086),
			node("n466", contract.SurfaceTaxiway, "", 41.989947, -87.924089),
			stand,
		},
		Edges: []contract.SurfaceEdge{
			{From: "n391", To: "n390", Taxiway: "E2", OneWay: true}, {From: "n390", To: "n489", Taxiway: "E2", OneWay: true},
			{From: "n489", To: "n485", Taxiway: "E"},
			{From: "n485", To: "n411", Taxiway: "FF"}, {From: "n411", To: "n752", Taxiway: "FF"},
			{From: "n752", To: "n410", Taxiway: "FF"}, {From: "n410", To: "n466", Taxiway: "FF"},
			{From: "n466", To: "s324"},
		},
	}
}

// arrivedOn27C is Ground with an arrival on 27C going to the stand past it.
func arrivedOn27C(t *testing.T) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return ohareFoxtrot(), true, nil
		}),
		Zones: newAuthority(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel})
	return h.Tune(groundChannel)
}

// At a simulated O'Hare UAL1793 was given a new route while it stood at the line on
// Foxtrot Foxtrot. The route began at that line, so it was never seen to arrive
// there. It was not offered to Tower, and stood two hours with three behind it.
func TestAnAircraftWhoseRouteBeginsAtTheLineIsOfferedForTheCrossing(t *testing.T) {
	h := arrivedOn27C(t)
	atTheLine := standingAt(41.987421, -87.924082)
	taxi := issuedTaxi(t, h, atTheLine)
	require.Equal(t, "n411", taxi.Path[0])
	require.Equal(t, "27C", taxi.HoldShort)
	assert.Equal(t, "27C", report(t, h, atTheLine))
}

// The line an arrival came off the runway over is where its route begins too. The
// route goes away from the runway there, so that is not where it crosses.
func TestAnArrivalIsNotOfferedAtTheLineItCameOffTheRunwayOver(t *testing.T) {
	h := arrivedOn27C(t)
	offTheRunway := standingAt(41.987474, -87.915818)
	taxi := issuedTaxi(t, h, offTheRunway)
	require.Equal(t, "n391", taxi.Path[0])
	require.Equal(t, "n411", taxi.ReservedTo)
	assert.Empty(t, report(t, h, offTheRunway))
	assert.Equal(t, "27C", report(t, h, standingAt(41.987473, -87.924084)))
}
