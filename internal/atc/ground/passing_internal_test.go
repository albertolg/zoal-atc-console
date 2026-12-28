package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// papaBeside28R is GJS4587's way at a simulated O'Hare: along Papa past two lines for
// 28R, and over 28C on Yankee. The places are the recorded diagram's. "over" is on the
// other side of 28R and "round" beyond its end, on the line of it.
func papaBeside28R() *diagram {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	field := &diagram{nodes: map[string]contract.SurfaceNode{}}
	field.surface = contract.Surface{AirportID: "KORD", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "10L", LatitudeDeg: 41.9689863, LongitudeDeg: -87.9315632}, {Ident: "28R", LatitudeDeg: 41.9690623, LongitudeDeg: -87.8837878}}},
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "10C", LatitudeDeg: 41.9656933, LongitudeDeg: -87.9315484}, {Ident: "28C", LatitudeDeg: 41.9657607, LongitudeDeg: -87.8918053}}},
	}}
	for _, at := range []contract.SurfaceNode{
		node("n712", "", 41.967411, -87.892031), node("n649", "28R", 41.967412, -87.891118),
		node("n650", "28R", 41.967417, -87.887789), node("n651", "", 41.967421, -87.886267),
		node("n734", "28C", 41.966757, -87.886481), node("n731", "", 41.964098, -87.889619),
		node("over", "", 41.9715, -87.8878), node("round", "", 41.9705, -87.8800),
	} {
		field.nodes[at.ID] = at
	}
	return field
}

func TestARouteThatOnlyPassesAHoldLineSaysSo(t *testing.T) {
	taxi := func(path ...string) TaxiInstruction {
		return TaxiInstruction{Destination: "SC15", HoldShort: "28R", HoldLine: "n649", Path: path}
	}
	field := papaBeside28R()
	along := taxi("n712", "n649", "n650", "n651", "n734", "n731")
	last := field.onlyPasses(along, "28R")
	require.NotNil(t, last)
	assert.Equal(t, linePlace{41.967417, -87.887789}, *last, "the second line, past which it is out of the way")
	assert.NotNil(t, beyondTheRunway(field, along, "28R", handoffForCrossing).passing)
	assert.Nil(t, beyondTheRunway(field, along, "28R", handoffForDeparture).passing)

	assert.Nil(t, field.onlyPasses(taxi("n712", "n649", "n650", "over"), "28R"), "over it, later on")
	assert.Nil(t, field.onlyPasses(taxi("n712", "n649", "n650", "n651", "round"), "28R"), "round the end")
	assert.Nil(t, field.onlyPasses(along, "28C"), "not the line it stands at")
	assert.Nil(t, field.onlyPasses(taxi("n712", "n650"), "28R"), "the line is not on the route")
	departing := along
	departing.Destination, departing.DestinationRunway = "28R", true
	assert.Nil(t, field.onlyPasses(departing, "28R"))
	var none *diagram
	assert.Nil(t, none.onlyPasses(along, "28R"))
}
