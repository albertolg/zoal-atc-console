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

// besideTheEndOf35L is Echo Alpha across 35L at Denver, Mike beside the runway and Mike
// two at the end of it, as the simulator's diagram has them.
func besideTheEndOf35L() contract.Surface {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	return contract.Surface{AirportID: "KDEN", Name: "Denver Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "17R", LatitudeDeg: 39.8612475, LongitudeDeg: -104.6601603}, {Ident: "35L", LatitudeDeg: 39.8283159, LongitudeDeg: -104.6605585}}},
	}, Nodes: []contract.SurfaceNode{
		node("east", "", 39.832240, -104.657000), node("holdE", "35L", 39.832252, -104.659311), node("over", "", 39.832261, -104.660509),
		node("holdW", "35L", 39.832270, -104.661720), node("junction", "", 39.832277, -104.662654), node("lima", "", 39.832283, -104.663806),
		node("north", "", 39.835049, -104.662617), node("corner", "", 39.829326, -104.662687), node("holdM2", "35L", 39.829320, -104.661763),
		node("start", "", 39.829308, -104.660548),
	}, Edges: []contract.SurfaceEdge{
		{From: "east", To: "holdE", Taxiway: "EA"}, {From: "holdE", To: "over", Taxiway: "EA"}, {From: "over", To: "holdW", Taxiway: "EA"},
		{From: "holdW", To: "junction", Taxiway: "EA"}, {From: "junction", To: "lima", Taxiway: "EA"},
		{From: "north", To: "junction", Taxiway: "M"}, {From: "junction", To: "corner", Taxiway: "M"},
		{From: "corner", To: "holdM2", Taxiway: "M2"}, {From: "holdM2", To: "start", Taxiway: "M2"},
	}}
}

// The recorded positions there, 158 to 170 minutes into a simulated flight. Both were
// told to line up from the east side, and their taxi went on across the runway.
var (
	swa1471East = facingAt(39.832250, -104.659240, 270)
	swa1471     = facingAt(39.832270, -104.661650, 271) // Across, with its tail to the runway.
	swa874      = facingAt(39.832280, -104.662430, 271) // In front of it, at Mike.
	swa2451     = facingAt(39.831800, -104.662660, 180) // On Mike, ahead of that one.
)

const (
	clearedFrom35L = "TEST123, runway three five left, cleared for takeoff."
	heldShortOf35L = "TEST123, hold short of runway three five left, traffic departing."
)

func towerAt35L(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	runways := newAuthority()
	return working(t, "KDEN", "KDEN_TWR", tower.Dependencies{
		Model: readyThenReadsBack("35L"),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return besideTheEndOf35L(), true, nil
		}),
		Runways: runways, Stations: stations(),
	}), runways
}

func ready35L(t *testing.T, h *scenario.Harness, view contract.WorldView) *contract.Transmission {
	t.Helper()
	result, err := h.World(view).Pilot(t.Context(), "ready runway three five left")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission
}

// SWA1471 was cleared for takeoff three times with its nose at SWA874, and nobody else
// could have 35L meanwhile.
func TestADepartureAcrossTheRunwayWaitsForTheOneOffItsNose(t *testing.T) {
	h, runways := towerAt35L(t)
	assert.Equal(t, heldShortOf35L, ready35L(t, h, seenFrom(swa1471, swa874)).Text)
	_, held := runways.held("KDEN", "17R/35L")
	assert.False(t, held, "the runway is somebody else's to use")

	cleared := reportAfter(t, h.World(seenFrom(swa1471)), time.Minute)
	require.NotNil(t, cleared.Transmission, "without calling again")
	assert.Equal(t, clearedFrom35L, cleared.Transmission.Text)
}

// One cleared before it went across loses the clearance when it stops there.
func TestADepartureStoppedAcrossTheRunwayBehindAnotherGivesItBack(t *testing.T) {
	h, runways := towerAt35L(t)
	cleared := ready35L(t, h, seenFrom(swa1471East))
	require.Equal(t, clearedFrom35L, cleared.Text)
	delivered(t, h, cleared.ID, true)

	cancelled := reportAfter(t, h.World(seenFrom(swa1471, swa874)), time.Second)
	require.NotNil(t, cancelled.Transmission)
	assert.Contains(t, cancelled.Transmission.Text, "cancel takeoff clearance, hold position")
	delivered(t, h, cancelled.Transmission.ID, true)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	_, held := runways.held("KDEN", "17R/35L")
	assert.False(t, held)
}

// SWA874 was held for SWA1471, which was behind it, and stood in the way on Mike.
func TestADepartureAcrossTheRunwayDoesNotWaitForTheOneBehindIt(t *testing.T) {
	h, _ := towerAt35L(t)
	assert.Equal(t, clearedFrom35L, ready35L(t, h, seenFrom(swa874, swa1471)).Text)

	h, _ = towerAt35L(t)
	assert.Equal(t, heldShortOf35L, ready35L(t, h, seenFrom(swa874, swa1471, swa2451)).Text, "one on its way is still ahead")
}
