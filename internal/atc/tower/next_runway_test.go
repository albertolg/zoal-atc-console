package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// papaAndYankee is the east end of 28R and 28C at O'Hare as the simulator's diagram
// has it: Papa beside 28R, with two hold lines for it, and Yankee past the end of 28C.
func papaAndYankee() contract.Surface {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	return contract.Surface{AirportID: "KORD", Name: "Chicago O'Hare Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "10L", LatitudeDeg: 41.9689863, LongitudeDeg: -87.9315632}, {Ident: "28R", LatitudeDeg: 41.9690623, LongitudeDeg: -87.8837878}}},
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "10C", LatitudeDeg: 41.9656933, LongitudeDeg: -87.9315484}, {Ident: "28C", LatitudeDeg: 41.9657607, LongitudeDeg: -87.8918053}}},
	}, Nodes: []contract.SurfaceNode{
		node("n712", "", 41.967411, -87.892031), node("n649", "28R", 41.967412, -87.891118),
		node("n650", "28R", 41.967417, -87.887789), node("n651", "", 41.967421, -87.886267),
		node("n720", "", 41.967492, -87.885861), node("n719", "", 41.967114, -87.886146),
		node("n734", "28C", 41.966757, -87.886481), node("n733", "", 41.966538, -87.886741),
		node("n732", "28C", 41.964248, -87.889441), node("n731", "", 41.964098, -87.889619),
	}, Edges: []contract.SurfaceEdge{
		{From: "n712", To: "n649", Taxiway: "P"}, {From: "n649", To: "n650", Taxiway: "P"},
		{From: "n650", To: "n651", Taxiway: "P"}, {From: "n651", To: "n720", Taxiway: "P"},
		{From: "n720", To: "n719", Taxiway: "Y"}, {From: "n719", To: "n734", Taxiway: "Y"},
		{From: "n734", To: "n733", Taxiway: "Y"}, {From: "n733", To: "n732", Taxiway: "Y"},
		{From: "n732", To: "n731", Taxiway: "Y"},
	}}
}

// The recorded places of GJS4587, on its way from 28C to the south cargo stands.
var (
	gjs4587AtPapa   = facingAt(41.967412, -87.891182, 89.9)  // Where it was cleared across 28R,
	gjs4587AtYankee = facingAt(41.966798, -87.886443, 214.8) // and where it stopped, at the line for 28C.
)

func onPapa(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	runways := newAuthority()
	return working(t, "KORD", "KORD_TWR", tower.Dependencies{
		Model: judging("crossing_request", 0.95, nil),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return papaAndYankee(), true, nil
		}),
		Runways: runways, Stations: stations(),
	}), runways
}

// clearedOver28R is GJS4587 cleared across 28R from Papa.
func clearedOver28R(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := onPapa(t)
	_, err := h.Coordination(t.Context(), lentToCross("28R", "SC15"))
	require.NoError(t, err)
	said := checksIn(t, h.World(contract.WorldView{Ownship: gjs4587AtPapa}))
	require.NotNil(t, said.Transmission)
	require.Equal(t, "TEST123, cross runway two eight right.", said.Transmission.Text)
	return h, runways
}

func holds28R(runways *authority) bool {
	_, held := runways.held("KORD", "10L/28R")
	return held
}

// At O'Hare GJS4587's taxi passed a hold line for 28R on the taxiway beside it, and
// never went onto the runway or round its end. It stopped at the line for 28C, and 28R
// was held for it for the other 102 minutes of the flight.
func TestACrossingThatOnlyPassedTheLineIsOverAtTheNextRunway(t *testing.T) {
	h, runways := clearedOver28R(t)
	along := facingAt(41.967417, -87.887789, 89.9)
	along.GroundspeedKts = 15
	h.World(contract.WorldView{Ownship: along})
	assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission)
	assert.True(t, holds28R(runways), "on its way, and it could still turn onto the runway")

	h.World(contract.WorldView{Ownship: gjs4587AtYankee})
	sent := reportAfter(t, h, time.Minute)
	assert.False(t, holds28R(runways))
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Ground")
	back := coordinated(t, sent.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleGround, back.To)
	assert.Nil(t, towerState(t, h).Crossing)
}

// Anywhere it could still be on its way across, the runway stays its own, however
// long it stands there.
func TestACrossingStoppedAnywhereElseKeepsTheRunway(t *testing.T) {
	moving := gjs4587AtYankee
	moving.GroundspeedKts = 8
	for name, own := range map[string]contract.AircraftState{
		"on the runway":                      facingAt(41.96903, -87.8878, 0),
		"between the line and the runway":    facingAt(41.9682, -87.8878, 0),
		"on Papa, past the line":             facingAt(41.967417, -87.887789, 89.9),
		"on Yankee, short of the other line": facingAt(41.967442, -87.886063, 109.3),
		"at the other line, facing back":     facingAt(41.966798, -87.886443, 34.8),
		"at the other line, still moving":    moving,
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := clearedOver28R(t)
			h.World(contract.WorldView{Ownship: own})
			for range 6 {
				assert.Nil(t, reportAfter(t, h, time.Minute).Transmission)
				assert.True(t, holds28R(runways))
			}
		})
	}
}

// The line for 28C on Yankee is past the end of the runway and 450 metres from it. One
// told to hold short there is waiting for it all the same.
func TestACrossingHeldAtALineFarPastTheEndIsClearedWithoutCalling(t *testing.T) {
	h, runways := onPapa(t)
	_, _, err := runways.Hold(t.Context(), contract.RunwayHold{
		Facility: "KORD", Runway: "10C/28C", FlightID: "flight-arriving", Purpose: "arrival", Until: time.Now().Add(time.Hour),
	})
	require.NoError(t, err)
	_, err = h.Coordination(t.Context(), lentToCross("28C", "SC15"))
	require.NoError(t, err)
	said := checksIn(t, h.World(contract.WorldView{Ownship: gjs4587AtYankee}))
	require.NotNil(t, said.Transmission)
	require.Contains(t, said.Transmission.Text, "hold short of runway two eight center")
	assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission)

	require.NoError(t, runways.Release(t.Context(), "KORD", "10C/28C", "flight-arriving"))
	cleared := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, "TEST123, cross runway two eight center.", cleared.Transmission.Text)
}
