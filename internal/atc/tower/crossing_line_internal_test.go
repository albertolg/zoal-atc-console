package tower

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// twoLines is a taxiway beside a runway with a way up to a hold line at two places, so
// that aircraft can be going to cross from either side of each other, and one that
// joins it at a narrow angle.
func twoLines() (contract.Surface, pavement) {
	threshold := geo.At(41.9883095, -87.8902418)
	at := func(along, side float64) geo.Point {
		west := threshold.Destination(270, along/geo.MetersPerNauticalMile)
		return west.Destination(180, side/geo.MetersPerNauticalMile)
	}
	node := func(id string, along, side float64, runway string) contract.SurfaceNode {
		kind, point := contract.SurfaceTaxiway, at(along, side)
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: point.LatitudeDeg, LongitudeDeg: point.LongitudeDeg}
	}
	far := at(3400, 0)
	runway := contract.Runway{WidthFt: 200, Ends: []contract.RunwayEnd{
		{Ident: "9C", LatitudeDeg: far.LatitudeDeg, LongitudeDeg: far.LongitudeDeg},
		{Ident: "27C", LatitudeDeg: threshold.LatitudeDeg, LongitudeDeg: threshold.LongitudeDeg}}}
	surface := contract.Surface{AirportID: "KORD", Runways: []contract.Runway{runway}, Nodes: []contract.SurfaceNode{
		node("a", 1000, 168, ""), node("b", 1150, 168, ""), node("c", 1400, 168, ""), node("d", 2100, 168, ""),
		node("lineB", 1150, 93, "27C"), node("lineC", 1400, 93, "9C"), node("slant", 1300, 210, ""),
	}, Edges: []contract.SurfaceEdge{
		{From: "a", To: "b", Taxiway: "E"}, {From: "b", To: "c", Taxiway: "E"}, {From: "c", To: "d", Taxiway: "E"},
		{From: "b", To: "lineB", Taxiway: "F"}, {From: "c", To: "lineC", Taxiway: "G"}, {From: "slant", To: "c", Taxiway: "H"},
	}}
	on, _ := runwayFor(surface, State{}, "27C", "")
	return surface, on
}

// Two that wait for each other wait for good. Nobody knows which way a stopped aircraft
// faces but the aircraft itself, so every place on the taxiways is tried with every facing.
func TestNoTwoCrossingAircraftAreBehindEachOther(t *testing.T) {
	surface, on := twoLines()
	nodes, _ := taxiways(surface)
	var standing []contract.AircraftState
	for _, edge := range surface.Edges {
		from, to := nodes[edge.From], nodes[edge.To]
		start, end := from.Position(), to.Position()
		for meters := 0.0; meters <= start.SurfaceMeters(end); meters += 25 {
			place := start.Destination(start.BearingTo(end), meters/geo.MetersPerNauticalMile)
			for heading := 0.0; heading < 360; heading += 45 {
				standing = append(standing, contract.AircraftState{
					LatitudeDeg: place.LatitudeDeg, LongitudeDeg: place.LongitudeDeg, HeadingDeg: heading, OnGround: true})
			}
		}
	}
	behind := func(own, other contract.AircraftState) bool {
		_, queued := queuedToCross(surface, on, contract.Input{World: contract.WorldView{Ownship: own, Tracks: []contract.Track{{
			ID: "other", LatitudeDeg: other.LatitudeDeg, LongitudeDeg: other.LongitudeDeg, OnGround: true, Motion: contract.MotionStopped,
		}}}})
		return queued
	}
	waiting := 0
	for i, one := range standing {
		for _, other := range standing[:i] {
			place, there := one.Position(), other.Position()
			if apart := place.SurfaceMeters(there); apart < 25 || apart > queueMeters || !behind(one, other) {
				continue
			}
			waiting++
			assert.False(t, behind(other, one), "%+v and %+v", one, other)
		}
	}
	assert.Positive(t, waiting)
}
