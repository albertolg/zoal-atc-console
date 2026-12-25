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

// endOf28R is the end of 28R at O'Hare as the simulator's diagram has it: hold lines on
// Victor six, on November and on Yankee, all for the one end.
func endOf28R() contract.Surface {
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
	}, Nodes: []contract.SurfaceNode{
		node("victor", "", 41.971709, -87.882802), node("november", "", 41.970445, -87.882801), node("yankee", "", 41.970231, -87.884442),
		node("holdV6", "28R", 41.970884, -87.882803), node("holdN", "28R", 41.970349, -87.883338), node("holdY", "28R", 41.969899, -87.884442),
	}, Edges: []contract.SurfaceEdge{
		{From: "victor", To: "holdV6", Taxiway: "V6"}, {From: "holdV6", To: "november", Taxiway: "V6"},
		{From: "november", To: "holdN", Taxiway: "N"}, {From: "holdN", To: "yankee", Taxiway: "N"},
		{From: "yankee", To: "holdY", Taxiway: "Y"},
	}}
}

// towerAt28R is Tower at O'Hare, with a pilot whose every call is this request for 28R.
func towerAt28R(t *testing.T, surface contract.Surface, intent string) (*scenario.Harness, *authority) {
	t.Helper()
	runways := newAuthority()
	return working(t, "KORD", "KORD_TWR", tower.Dependencies{
		Model: judging(intent, 0.95, map[string]string{"runway": "28R"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
		Runways: runways, Stations: stations(),
	}), runways
}

// facingAt is an aircraft on the ground at a recorded place and heading.
func facingAt(latitude, longitude, heading float64) contract.AircraftState {
	return contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude, HeadingDeg: heading, OnGround: true}
}

// The recorded positions at the end of 28R, 55 minutes into a simulated flight.
var (
	rpa4393 = facingAt(41.970886, -87.882803, 179.5) // First on Victor six, for 28R.
	aal1792 = facingAt(41.971473, -87.882812, 179.3) // Behind it.
	ual2744 = facingAt(41.970342, -87.883400, 81.7)  // At the line on November, going to 22L by Victor six.
	aal2896 = facingAt(41.970228, -87.885311, 89.9)  // Behind that one, going the same way.
	aal249  = facingAt(41.970228, -87.886098, 89.9)  // Behind both, for 28R from Yankee.
)

// seenFrom is the world of one aircraft with the others standing about it.
func seenFrom(own contract.AircraftState, others ...contract.AircraftState) contract.WorldView {
	view := contract.WorldView{Ownship: own}
	for _, other := range others {
		view = stoppedAt(view, [2]float64{other.LatitudeDeg, other.LongitudeDeg}, "OTHER")
	}
	return view
}

// RPA4393 waited 27 minutes behind UAL2744, which was waiting for it. Each was at the
// hold line of its own taxiway.
func TestOneWaitingToCrossAtAnotherEntryIsNotAheadInTheLine(t *testing.T) {
	for name, others := range map[string][]contract.AircraftState{
		"the one crossing":            {ual2744},
		"and one behind each of them": {ual2744, aal2896, aal1792},
		"and one close behind it":     {ual2744, facingAt(41.970258, -87.884175, 81.8)},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := towerAt28R(t, endOf28R(), "departure_request")
			result, err := h.World(seenFrom(rpa4393, others...)).Pilot(t.Context(), "ready runway two eight right")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
		})
	}
}

// Held short for something else first, it goes without calling again, as RPA4393
// was never given the chance to.
func TestADepartureHeldShortIsNotKeptByOneAtAnotherEntry(t *testing.T) {
	h, _ := towerAt28R(t, endOf28R(), "departure_request")
	ahead := facingAt(41.970700, -87.882802, 179.5)
	held, err := h.World(seenFrom(rpa4393, ahead, ual2744)).Pilot(t.Context(), "ready runway two eight right")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold short", "one on its own taxiway is ahead of it")

	cleared, err := h.World(seenFrom(rpa4393, ual2744)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}

// Everybody who is in the line, or in the way, still holds the one behind.
func TestOneInTheLineOrInTheWayIsStillAhead(t *testing.T) {
	oneTaxiway := endOf28R()
	for i := range oneTaxiway.Edges {
		oneTaxiway.Edges[i].Taxiway = "V6"
	}
	noLines := endOf28R()
	noLines.Nodes, noLines.Edges = nil, nil
	alongside := rpa4393
	alongside.HeadingDeg = 90
	moving := seenFrom(rpa4393, ual2744)
	moving.Tracks[0].Motion, moving.Tracks[0].GroundspeedKts = contract.MotionMoving, 8

	for name, c := range map[string]struct {
		surface contract.Surface
		view    contract.WorldView
	}{
		"the first on its own taxiway":        {endOf28R(), seenFrom(aal1792, rpa4393, ual2744)},
		"one it has to pass on November":      {endOf28R(), seenFrom(aal249, aal2896, ual2744)},
		"two lines, one taxiway":              {oneTaxiway, seenFrom(rpa4393, ual2744)},
		"a field with no hold lines":          {noLines, seenFrom(rpa4393, ual2744)},
		"still taxiing along beside it":       {endOf28R(), seenFrom(alongside, ual2744)},
		"the other one is moving":             {endOf28R(), moving},
		"AAL1792 over its line, another run":  {endOf28R(), seenFrom(facingAt(41.970935, -87.882804, 179.3), facingAt(41.97035, -87.883334, 256.7))},
		"stopped on the way out to the start": {endOf28R(), seenFrom(rpa4393, facingAt(41.970300, -87.883150, 256.7))},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := towerAt28R(t, c.surface, "departure_request")
			result, err := h.World(c.view).Pilot(t.Context(), "ready runway two eight right")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "hold short of runway two eight right, traffic departing")
			_, held := runways.held("KORD", "10L/28R")
			assert.False(t, held)
		})
	}
}

// Two first at their own entries are not both sent onto the runway: the place it is
// waited in is one aircraft's.
func TestTwoFirstAtTheirOwnEntriesDoNotBothLineUp(t *testing.T) {
	h, runways := towerAt28R(t, endOf28R(), "departure_request")
	_, taken, err := runways.Hold(t.Context(), contract.RunwayHold{Facility: "KORD", Runway: contract.LineUpSpot("28R"),
		FlightID: "UAL2744", Purpose: "line_up", Until: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	require.True(t, taken)
	result, err := h.World(seenFrom(rpa4393, ual2744)).Pilot(t.Context(), "ready runway two eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold short of runway two eight right")
}

// The other way round: one to cross from Victor six is not behind an aircraft at the
// line on November, which may be waiting for the pavement it stands on. One ahead of
// it on Victor six it is behind.
func TestACrossingIsNotBehindOneAtAnotherEntry(t *testing.T) {
	said := func(others ...contract.AircraftState) string {
		h, _ := towerAt28R(t, endOf28R(), "crossing_request")
		_, err := h.Coordination(t.Context(), lentToCross("28R", "22L"))
		require.NoError(t, err)
		result := checksIn(t, h.World(seenFrom(rpa4393, others...)))
		require.NotNil(t, result.Transmission)
		return result.Transmission.Text
	}
	assert.Contains(t, said(ual2744), "cross runway two eight right")
	assert.Contains(t, said(facingAt(41.970700, -87.882802, 179.5), ual2744), "hold short of runway two eight right")
}
