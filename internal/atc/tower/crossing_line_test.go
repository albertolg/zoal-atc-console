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

// lineFor27C is where O'Hare's arrivals cross 27C to the north, as the simulator's
// diagram has it: Echo beside the runway, and Foxtrot Foxtrot up to the hold line.
func lineFor27C() contract.Surface {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	return contract.Surface{AirportID: "KORD", Name: "Chicago O'Hare Intl", Runways: []contract.Runway{
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "9C", LatitudeDeg: 41.9883034, LongitudeDeg: -87.9315687}, {Ident: "27C", LatitudeDeg: 41.9883095, LongitudeDeg: -87.8902418}}},
	}, Nodes: []contract.SurfaceNode{
		node("west", "", 41.986790, -87.926400), node("corner", "", 41.986791, -87.924086), node("east", "", 41.986793, -87.920152),
		node("holdFF", "9C", 41.987473, -87.924084), node("runway", "", 41.988303, -87.924086), node("north", "9C", 41.989130, -87.924090),
	}, Edges: []contract.SurfaceEdge{
		{From: "west", To: "corner", Taxiway: "E"}, {From: "corner", To: "east", Taxiway: "E"},
		{From: "corner", To: "holdFF", Taxiway: "FF"}, {From: "holdFF", To: "runway", Taxiway: "FF"}, {From: "runway", To: "north", Taxiway: "FF"},
	}}
}

// The recorded positions in the line to cross 27C, 101 and 147 minutes into a simulated flight.
var (
	aal2644 = facingAt(41.986795, -87.923914, 287) // First, at the corner.
	eny3413 = facingAt(41.986792, -87.923115, 270) // Behind it.
	aal423  = facingAt(41.986791, -87.923854, 270) // First, the second time.
	skw5105 = facingAt(41.986792, -87.923066, 270) // Behind that one.
)

// crossing27C is an aircraft lent to Tower to cross 27C, and what it is told when it calls.
func crossing27C(t *testing.T, view contract.WorldView) (*scenario.Harness, *authority, string) {
	t.Helper()
	runways := newAuthority()
	h := working(t, "KORD", "KORD_TWR", tower.Dependencies{
		Model: judging("crossing_request", 0.95, map[string]string{"runway": "27C"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return lineFor27C(), true, nil
		}),
		Runways: runways, Stations: stations(),
	})
	_, err := h.Coordination(t.Context(), lentToCross("27C", "Hanger"))
	require.NoError(t, err)
	result := checksIn(t, h.World(view))
	require.NotNil(t, result.Transmission)
	return h, runways, result.Transmission.Text
}

// At O'Hare ENY3413 was cleared across 27C from 66 metres behind AAL2644, on the taxiway
// beside the runway, and SKW5105 from behind AAL423. Neither could move.
func TestACrossingWaitsForTheOneAheadOnTheTaxiwayBesideTheRunway(t *testing.T) {
	for name, line := range map[string][2]contract.AircraftState{
		"ENY3413 behind AAL2644": {aal2644, eny3413}, "SKW5105 behind AAL423": {aal423, skw5105},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := line[0], line[1]
			h, runways, said := crossing27C(t, seenFrom(second, first))
			assert.Equal(t, "TEST123, hold short of runway two seven center.", said)
			_, held := runways.held("KORD", "9C/27C")
			assert.False(t, held, "the runway is still anybody's")

			h.World(seenFrom(second))
			next := reportAfter(t, h, time.Minute)
			require.NotNil(t, next.Transmission, "first in the line now, without calling again")
			assert.Contains(t, next.Transmission.Text, "cross runway two seven center")

			_, _, said = crossing27C(t, seenFrom(first, second))
			assert.Contains(t, said, "cross runway two seven center", "the first is not behind the second")
		})
	}
}

// Whoever is not on its way to the line does not hold a crossing.
func TestACrossingWaitsOnlyForOneOnItsWay(t *testing.T) {
	for name, other := range map[string]contract.AircraftState{
		"past the corner":           facingAt(41.986790, -87.924700, 270),
		"behind it":                 facingAt(41.986792, -87.922300, 270),
		"on another taxiway beside": facingAt(41.986500, -87.923700, 270),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, said := crossing27C(t, seenFrom(eny3413, other))
			assert.Contains(t, said, "cross runway two seven center")
		})
	}
}
