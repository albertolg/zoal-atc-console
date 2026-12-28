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

// entryTo8R is where Mike, beside 08R at Miami, and Quebec, from the south, meet at the
// west end of it, as the simulator's diagram has it.
func entryTo8R() contract.Surface {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	return contract.Surface{AirportID: "KMIA", Name: "Miami Intl", Runways: []contract.Runway{
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "8R", LatitudeDeg: 25.8007005, LongitudeDeg: -80.3014304}, {Ident: "26L", LatitudeDeg: 25.8020175, LongitudeDeg: -80.2695354}}},
	}, Nodes: []contract.SurfaceNode{
		node("mike", "", 25.799767, -80.29758), node("papa", "", 25.799694, -80.299357), node("holdM", "8R", 25.799678, -80.299751),
		node("quebec", "", 25.798377, -80.298034), node("november", "", 25.79888, -80.299019), node("holdQ", "8R", 25.799321, -80.299876),
		node("in", "", 25.799471, -80.300171), node("join", "", 25.799642, -80.300507), node("end", "", 25.799951, -80.301115),
	}, Edges: []contract.SurfaceEdge{
		{From: "mike", To: "papa", Taxiway: "M"}, {From: "papa", To: "holdM", Taxiway: "M"}, {From: "holdM", To: "join", Taxiway: "M"},
		{From: "quebec", To: "november", Taxiway: "Q"}, {From: "november", To: "holdQ", Taxiway: "Q"}, {From: "holdQ", To: "in", Taxiway: "Q"},
		{From: "in", To: "join", Taxiway: "Q"}, {From: "join", To: "end", Taxiway: "M1"},
	}}
}

// The recorded positions there, 11 minutes into a simulated flight, and of a departure
// on its roll.
var (
	dal2428  = facingAt(25.79930, -80.29983, 300) // First on Quebec.
	dal1211  = facingAt(25.79968, -80.29969, 268) // First on Mike, where the other has to pass.
	rolling8 = facingAt(25.80101, -80.29387, 87)
)

const (
	clearedFrom8R = "TEST123, runway zero eight right, cleared for takeoff."
	heldShortOf8R = "TEST123, hold short of runway zero eight right, traffic departing."
	cancelled8R   = "TEST123, cancel takeoff clearance, hold position, hold short of runway zero eight right, traffic departing."
)

func towerAt8R(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	runways := newAuthority()
	return working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: readyThenReadsBack("8R"),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return entryTo8R(), true, nil
		}),
		Runways: runways, Stations: stations(),
	}), runways
}

func ready8R(t *testing.T, h *scenario.Harness, view contract.WorldView) *contract.Transmission {
	t.Helper()
	result, err := h.World(view).Pilot(t.Context(), "ready runway eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission
}

func has8R(runways *authority) (pavement, spot bool) {
	_, pavement = runways.held("KMIA", "8R/26L")
	_, spot = runways.held("KMIA", contract.LineUpSpot("8R"))
	return pavement, spot
}

// withRolling adds a departure on its roll to what an aircraft sees.
func withRolling(view contract.WorldView) contract.WorldView {
	view = stoppedAt(view, [2]float64{rolling8.LatitudeDeg, rolling8.LongitudeDeg}, "ROLLING")
	last := &view.Tracks[len(view.Tracks)-1]
	last.Motion, last.GroundspeedKts, last.GroundTrackDeg = contract.MotionMoving, 80, 87
	return view
}

// DAL2428 called first and was lined up, then cleared, with DAL1211 in front of it. It
// could not move, and nobody had the runway for four minutes. DAL1211 had not called.
func TestTheOneInFrontWhereTwoTaxiwaysMeetGoesFirst(t *testing.T) {
	for name, view := range map[string]contract.WorldView{
		"the runway is free":  seenFrom(dal2428, dal1211),
		"a departure rolling": withRolling(seenFrom(dal2428, dal1211)),
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := towerAt8R(t)
			assert.Equal(t, heldShortOf8R, ready8R(t, h, view).Text)
			pavement, spot := has8R(runways)
			assert.False(t, pavement || spot, "the one in front can have it")
			waiting := reportAfter(t, h, time.Minute)
			assert.Nil(t, waiting.Transmission)
			assert.Equal(t, "tower_held_departure_behind_another", waiting.NoActionReason)

			front, _ := towerAt8R(t)
			assert.Equal(t, clearedFrom8R, ready8R(t, front, seenFrom(dal1211, dal2428)).Text, "it does not wait for the one behind it")

			cleared := reportAfter(t, h.World(seenFrom(dal2428)), time.Minute)
			require.NotNil(t, cleared.Transmission, "it does not have to call again")
			assert.Equal(t, clearedFrom8R, cleared.Transmission.Text)
		})
	}
}

// clearedThenBlocked is one cleared from Quebec, before another stopped in front of it on
// Mike, and told so.
func clearedThenBlocked(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := towerAt8R(t)
	cleared := ready8R(t, h, seenFrom(dal2428))
	require.Equal(t, clearedFrom8R, cleared.Text)
	delivered(t, h, cleared.ID, true)
	cancelled := reportAfter(t, h.World(seenFrom(dal2428, dal1211)), time.Second)
	require.NotNil(t, cancelled.Transmission)
	require.Equal(t, cancelled8R, cancelled.Transmission.Text)
	delivered(t, h, cancelled.Transmission.ID, true)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	pavement, spot := has8R(runways)
	require.False(t, pavement || spot, "the one in front can have it")
	return h, runways
}

// UAL2417 lost its clearance and waited 16 minutes. It may not be told to line up after
// that, so every later one that could be was put in front of it.
func TestADepartureThatLostItsClearanceIsNextWhenTheOneInFrontHasGone(t *testing.T) {
	h, runways := clearedThenBlocked(t)
	require.Nil(t, reportAfter(t, h.World(withRolling(seenFrom(dal2428))), time.Second).Transmission)
	_, spot := has8R(runways)
	assert.True(t, spot, "nobody is lined up in front of it")

	cleared := reportAfter(t, h.World(seenFrom(dal2428)), time.Second)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, clearedFrom8R, cleared.Transmission.Text)
}

// The place it keeps is no use to it with another in front, who would wait for it.
func TestADepartureThatLostItsClearanceLetsTheNextInFrontGo(t *testing.T) {
	h, runways := clearedThenBlocked(t)
	require.Nil(t, reportAfter(t, h.World(withRolling(seenFrom(dal2428))), time.Second).Transmission)
	_, spot := has8R(runways)
	require.True(t, spot)
	require.Nil(t, reportAfter(t, h.World(withRolling(seenFrom(dal2428, dal1211))), time.Second).Transmission)
	_, spot = has8R(runways)
	assert.False(t, spot)
}

// Nor is it kept from an arrival.
func TestADepartureThatLostItsClearanceLetsAnArrivalLand(t *testing.T) {
	h, runways := clearedThenBlocked(t)
	require.Nil(t, reportAfter(t, h.World(withRolling(seenFrom(dal2428))), time.Second).Transmission)
	view := withRolling(seenFrom(dal2428))
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "track-ARRIVAL", Class: contract.TrackParticipant, Callsign: "ARRIVAL", LatitudeDeg: 25.7983, LongitudeDeg: -80.3570,
		AltitudeFtMSL: 1000, GroundspeedKts: 140, GroundTrackDeg: 87, Motion: contract.MotionMoving, VerticalSpeedFpm: -700,
	})
	require.Nil(t, reportAfter(t, h.World(view), time.Second).Transmission)
	_, spot := has8R(runways)
	assert.False(t, spot)
}
