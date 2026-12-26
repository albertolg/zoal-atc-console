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

const (
	clearedFrom27L   = "TEST123, runway two seven left, cleared for takeoff."
	cancelledTakeoff = "TEST123, cancel takeoff clearance, hold position, hold short of runway two seven left, traffic departing."
	cancelledLineUp  = "TEST123, hold position, hold short of runway two seven left, traffic departing."
)

// eastOf27L is the east entry to 27L at O'Hare as the simulator's diagram has it:
// Bravo, and Papa Papa up to the hold line.
func eastOf27L() contract.Surface {
	node := func(id string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	line := node("line", 41.983077, -87.890365)
	line.Kind, line.Runway = contract.SurfaceRunwayHold, "27L"
	return contract.Surface{AirportID: "KORD", Name: "Chicago O'Hare Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "9R", LatitudeDeg: 41.983889, LongitudeDeg: -87.9315728}, {Ident: "27L", LatitudeDeg: 41.9838935, LongitudeDeg: -87.8902081}}},
	}, Nodes: []contract.SurfaceNode{
		node("bravo", 41.979203, -87.893974), node("corner", 41.981228, -87.890723), node("turn", 41.981426, -87.890490),
		node("papa", 41.981678, -87.890372), line,
	}, Edges: []contract.SurfaceEdge{
		{From: "bravo", To: "corner", Taxiway: "B"}, {From: "corner", To: "turn", Taxiway: "PP"},
		{From: "turn", To: "papa", Taxiway: "PP"}, {From: "papa", To: "line", Taxiway: "PP"},
	}}
}

// The recorded positions in the line for 27L, 89 minutes into a simulated flight.
var (
	asa583       = facingAt(41.983020, -87.890365, 0)    // First, at the hold line.
	skw5475      = facingAt(41.982424, -87.890368, 0)    // Second.
	ual751       = facingAt(41.981826, -87.890371, 0)    // Third.
	ual2297      = facingAt(41.981291, -87.890647, 41.8) // Fourth, where it stopped,
	ual2297Calls = facingAt(41.979203, -87.893956, 35.6) // and where it called.
)

// towerAt27L is Tower at that entry, with a pilot who asks for 27L and then reads back.
func towerAt27L(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	return towerAt27LHearing(t, readyThenReadsBack("27L"))
}

func towerAt27LHearing(t *testing.T, model contract.LanguageModel) (*scenario.Harness, *authority) {
	t.Helper()
	runways := newAuthority()
	return working(t, "KORD", "KORD_TWR", tower.Dependencies{
		Model: model,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return eastOf27L(), true, nil
		}),
		Runways: runways, Stations: stations(),
	}), runways
}

// ready27L is the pilot calling ready, and what is said back.
func ready27L(t *testing.T, h *scenario.Harness, view contract.WorldView) *contract.Transmission {
	t.Helper()
	result, err := h.World(view).Pilot(t.Context(), "ready runway two seven left")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission
}

// UAL2297 called 500 metres from the runway, before the three in front of it had
// called, and was cleared for takeoff. None of the eight there left in 90 minutes.
func TestADepartureStillOnItsWayToTheLineIsNotCleared(t *testing.T) {
	h, runways := towerAt27L(t)
	said := ready27L(t, h, seenFrom(ual2297Calls, asa583, skw5475, ual751))
	assert.Equal(t, "TEST123, hold short of runway two seven left.", said.Text)
	_, held := runways.held("KORD", "9R/27L")
	assert.False(t, held)

	h.World(seenFrom(ual2297, asa583, skw5475, ual751))
	waiting := reportAfter(t, h, time.Minute)
	assert.Nil(t, waiting.Transmission)
	assert.Equal(t, "tower_held_departure_behind_another", waiting.NoActionReason)

	h.World(seenFrom(ual2297))
	cleared := reportAfter(t, h, time.Minute)
	require.NotNil(t, cleared.Transmission, "first in the line, it does not have to call again")
	assert.Equal(t, clearedFrom27L, cleared.Transmission.Text)
}

func TestAnyoneOnTheWayToTheHoldLineIsAhead(t *testing.T) {
	taxiing := func(own contract.AircraftState, other contract.AircraftState, track float64) contract.WorldView {
		view := seenFrom(own, other)
		view.Tracks[0].Motion, view.Tracks[0].GroundspeedKts, view.Tracks[0].GroundTrackDeg = contract.MotionMoving, 12, track
		return view
	}
	for name, c := range map[string]struct {
		view  contract.WorldView
		ahead bool
	}{
		"the first, 190 metres farther on": {seenFrom(ual2297, asa583), true},
		"one taxiing up to the line":       {taxiing(ual2297, asa583, 0), true},
		"nobody":                           {seenFrom(ual2297), false},
		"one behind it":                    {seenFrom(ual2297, facingAt(41.980890, -87.891272, 50)), false},
		"one beside the taxiway":           {seenFrom(ual2297, facingAt(41.983020, -87.889900, 0)), false},
		"one coming back":                  {taxiing(ual2297, asa583, 180), false},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := towerAt27L(t)
			said := ready27L(t, h, c.view).Text
			if c.ahead {
				assert.Equal(t, "TEST123, hold short of runway two seven left, traffic departing.", said)
			} else {
				assert.Equal(t, clearedFrom27L, said)
			}
		})
	}
}
