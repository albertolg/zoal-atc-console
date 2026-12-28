//go:build explore

package exploration_test

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The field every exploration flies: Ottawa, cut down to one taxi route, from
// gate 12 to runway 25, that has to cross 14 on the way.

const (
	groundChannel    contract.FrequencyHz = 121900000
	towerChannel     contract.FrequencyHz = 118800000
	departureChannel contract.FrequencyHz = 128175000
)

var places = map[string][2]float64{
	"gate12": {45.312667, -75.6762},
	"hold07": {45.312749, -75.679955},
	"a1":     {45.313566, -75.677047},
	"a2":     {45.316543, -75.670657},
	"hold14": {45.319032, -75.665317},
	// The line on the other side, for an aircraft coming back from 25.
	"east14": {45.320108, -75.663008},
	"a3":     {45.320298, -75.662601},
	"a4":     {45.32374, -75.655216},
	"hold25": {45.327551, -75.648194},
	// On 14/32 itself, which is where a crossing actually happens. It matters
	// that hold14 above is 106 metres from that centreline: an aircraft
	// correctly holding short is inside the margin that means "on the runway",
	// so being near the pavement cannot be what ends a crossing. Being seen on
	// it first is.
	"on1432": {45.323050, -75.668050},
}

// cyow is the field's surface.
func cyow() contract.Surface {
	node := func(id string, kind contract.SurfaceNodeKind, name, runway, at string) contract.SurfaceNode {
		return contract.SurfaceNode{
			ID: id, Kind: kind, Name: name, Runway: runway,
			LatitudeDeg: places[at][0], LongitudeDeg: places[at][1],
		}
	}
	return contract.Surface{
		AirportID: "CYOW",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "07", LatitudeDeg: 45.3132, LongitudeDeg: -75.6813},
				{Ident: "25", LatitudeDeg: 45.3283, LongitudeDeg: -75.6489},
			}},
			{Ends: []contract.RunwayEnd{
				{Ident: "14", LatitudeDeg: 45.3306, LongitudeDeg: -75.6764},
				{Ident: "32", LatitudeDeg: 45.3155, LongitudeDeg: -75.6597},
			}},
		},
		Nodes: []contract.SurfaceNode{
			node("CYOW_GATE12", contract.SurfaceParking, "Gate 12", "", "gate12"),
			node("CYOW_H07", contract.SurfaceRunwayHold, "", "07", "hold07"),
			node("CYOW_A1", contract.SurfaceTaxiway, "A", "", "a1"),
			node("CYOW_A2", contract.SurfaceTaxiway, "A", "", "a2"),
			node("CYOW_H14", contract.SurfaceRunwayHold, "", "14", "hold14"),
			node("CYOW_H14E", contract.SurfaceRunwayHold, "", "14", "east14"),
			node("CYOW_A3", contract.SurfaceTaxiway, "A", "", "a3"),
			node("CYOW_A4", contract.SurfaceTaxiway, "A", "", "a4"),
			node("CYOW_H25", contract.SurfaceRunwayHold, "", "25", "hold25"),
		},
		Edges: []contract.SurfaceEdge{
			{From: "CYOW_GATE12", To: "CYOW_A1", Taxiway: "C"},
			{From: "CYOW_A1", To: "CYOW_H07", Taxiway: "A"},
			{From: "CYOW_A1", To: "CYOW_A2", Taxiway: "A"},
			{From: "CYOW_A2", To: "CYOW_H14", Taxiway: "A"},
			{From: "CYOW_H14", To: "CYOW_H14E", Taxiway: "A"},
			{From: "CYOW_H14E", To: "CYOW_A3", Taxiway: "A"},
			{From: "CYOW_A3", To: "CYOW_A4", Taxiway: "A"},
			{From: "CYOW_A4", To: "CYOW_H25", Taxiway: "B"},
		},
	}
}

// at is the aircraft standing at one of the places.
func at(where string) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1], OnGround: true,
	}}
}

// from puts the aircraft a distance and bearing from a field, pointing away.
func from(field contract.Airport, miles, bearingDeg, altitudeFt float64) contract.WorldView {
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: field.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg: field.LongitudeDeg +
			meters*math.Sin(radians)/(111320*math.Cos(field.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, HeadingDeg: bearingDeg, GroundspeedKts: 220,
	}}
}
