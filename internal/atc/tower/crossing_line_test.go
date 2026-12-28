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

// roundTheEndOf34R is where Denver's arrivals cross 34R to the terminals, as the
// simulator's diagram has it. The taxiway goes round the end of the runway, and the
// hold line is 440 metres before it.
func roundTheEndOf34R() contract.Surface {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	return contract.Surface{AirportID: "KDEN", Name: "Denver Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "16L", LatitudeDeg: 39.8970398, LongitudeDeg: -104.6868232}, {Ident: "34R", LatitudeDeg: 39.8641071, LongitudeDeg: -104.6872056}}},
	}, Nodes: []contract.SurfaceNode{
		node("delta", "", 39.865256, -104.694311), node("five", "", 39.860576, -104.690875), node("corner", "", 39.860356, -104.690408),
		node("west", "", 39.860383, -104.694367), node("near", "34R", 39.860352, -104.689737), node("far", "34R", 39.860320, -104.685112),
	}, Edges: []contract.SurfaceEdge{
		{From: "delta", To: "five", Taxiway: "D5"}, {From: "five", To: "corner", Taxiway: "D5"}, {From: "west", To: "corner", Taxiway: "WB"},
		{From: "corner", To: "near", Taxiway: "WB"}, {From: "near", To: "far", Taxiway: "WB"},
	}}
}

// The recorded positions there, 89 and 151 minutes into a simulated flight.
var (
	swa1645 = facingAt(39.860350, -104.689800, 90)  // First, at the hold line.
	skw420x = facingAt(39.860418, -104.690537, 122) // Behind it.
	swa3428 = facingAt(39.860860, -104.691080, 151) // Behind SKW420X, an hour later.
)

// crossing34R is an aircraft lent to Tower to cross 34R, and what it is told when it calls.
func crossing34R(t *testing.T, view contract.WorldView) (*scenario.Harness, *contract.Transmission) {
	t.Helper()
	return crossing34ROn(t, roundTheEndOf34R(), view)
}

func crossing34ROn(t *testing.T, surface contract.Surface, view contract.WorldView) (*scenario.Harness, *contract.Transmission) {
	t.Helper()
	h := working(t, "KDEN", "KDEN_TWR", tower.Dependencies{
		Model: judging("crossing_request", 0.95, map[string]string{"runway": "34R"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
		Runways: newAuthority(), Stations: stations(),
	})
	_, err := h.Coordination(t.Context(), lentToCross("34R", "Gate C23"))
	require.NoError(t, err)
	result := checksIn(t, h.World(view))
	require.NotNil(t, result.Transmission)
	return h, result.Transmission
}

// At Denver SKW420X was cleared across 34R from behind SWA1645, 500 metres from the runway.
func TestACrossingWaitsForTheOneAheadAtALineFarFromTheRunway(t *testing.T) {
	for name, line := range map[string][2]contract.AircraftState{
		"SKW420X behind SWA1645": {swa1645, skw420x}, "SWA3428 behind SKW420X": {skw420x, swa3428},
	} {
		t.Run(name, func(t *testing.T) {
			_, said := crossing34R(t, seenFrom(line[1], line[0]))
			assert.Equal(t, "TEST123, hold short of runway three four right.", said.Text)
			_, said = crossing34R(t, seenFrom(line[0], line[1]))
			assert.Contains(t, said.Text, "cross runway three four right", "the first is not behind the second")
		})
	}
}

// Neither had moved when the way was free. They were told nothing more, and SKW420X stood
// there for 88 minutes with three others behind it.
func TestAnAircraftStoppedWhereItWasToldToHoldIsClearedAcross(t *testing.T) {
	h, _ := crossing34R(t, seenFrom(skw420x, swa1645))
	require.Nil(t, reportAfter(t, h, time.Minute).Transmission)
	cleared := reportAfter(t, h.World(seenFrom(skw420x)), time.Minute)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cross runway three four right")
}

func TestACancelledCrossingFarFromTheRunwayIsClearedAgain(t *testing.T) {
	h, said := crossing34R(t, seenFrom(skw420x))
	delivered(t, h, said.ID, true)
	require.Nil(t, reportAfter(t, h, 80*time.Second).Transmission)
	cancelled := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, cancelled.Transmission)
	require.Contains(t, cancelled.Transmission.Text, "cancel crossing clearance")
	delivered(t, h, cancelled.Transmission.ID, true)
	require.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)

	cleared := reportAfter(t, h, 2*time.Minute)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cross runway three four right")
}

// One that has gone somewhere else is not waiting there any more.
func TestAnAircraftThatTaxiedAwayFromWhereItWasToldToHoldIsNotCleared(t *testing.T) {
	h, _ := crossing34R(t, seenFrom(skw420x, swa1645))
	gone := reportAfter(t, h.World(seenFrom(facingAt(39.860383, -104.694367, 270))), time.Minute)
	assert.Nil(t, gone.Transmission)
	assert.Equal(t, "tower_held_crossing_not_at_the_runway", gone.Outcome.NoActionReason)
}

// eastOf34R is the other side of the same end: Foxtrot comes down past the end of the
// runway to the hold line, and Charlie Sierra and Bravo November join it from the east.
func eastOf34R() contract.Surface {
	surface := roundTheEndOf34R()
	node := func(id string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	surface.Nodes = append(surface.Nodes,
		node("north", 39.864270, -104.685060), node("junction", 39.861402, -104.685093), node("south", 39.856890, -104.685150),
		node("golf", 39.861390, -104.683940), node("november", 39.860310, -104.683950))
	surface.Edges = append(surface.Edges,
		contract.SurfaceEdge{From: "north", To: "junction", Taxiway: "F"}, contract.SurfaceEdge{From: "junction", To: "far", Taxiway: "F"},
		contract.SurfaceEdge{From: "far", To: "south", Taxiway: "F"}, contract.SurfaceEdge{From: "golf", To: "junction", Taxiway: "CS"},
		contract.SurfaceEdge{From: "november", To: "far", Taxiway: "BN"}, contract.SurfaceEdge{From: "golf", To: "november", Taxiway: "G"})
	return surface
}

// The recorded positions there, 90 minutes into a simulated flight.
var (
	skw5686 = facingAt(39.860462, -104.685111, 191) // First, at the hold line and farthest from the runway.
	skw3876 = facingAt(39.861068, -104.685097, 181) // Behind it on Foxtrot.
	skw5757 = facingAt(39.861399, -104.684762, 271) // On Charlie Sierra.
	skw5306 = facingAt(39.861666, -104.685090, 180) // Behind SKW3876.
	ual1521 = facingAt(39.862260, -104.685080, 180) // Behind that one, still with Ground.
	fft2797 = facingAt(39.860315, -104.684342, 270) // On Bravo November.
)

// SKW5686 was held behind the aircraft behind it for 137 minutes, because they were
// nearer the runway. They were cleared five times and could not move.
func TestTheFirstAtALineRoundTheEndOfTheRunwayIsClearedAcrossFirst(t *testing.T) {
	everybody := []contract.AircraftState{skw5686, skw3876, skw5757, skw5306, ual1521, fft2797}
	others := func(i int) []contract.AircraftState {
		return append(append([]contract.AircraftState{}, everybody[:i]...), everybody[i+1:]...)
	}
	_, said := crossing34ROn(t, eastOf34R(), seenFrom(skw5686, others(0)...))
	assert.Contains(t, said.Text, "cross runway three four right")
	for i, own := range everybody[1:] {
		_, said = crossing34ROn(t, eastOf34R(), seenFrom(own, others(i+1)...))
		assert.Equal(t, "TEST123, hold short of runway three four right.", said.Text, "%+v", own)
	}

	h, said := crossing34ROn(t, eastOf34R(), seenFrom(skw3876, others(1)...))
	require.Contains(t, said.Text, "hold short")
	cleared := reportAfter(t, h.World(seenFrom(skw3876, everybody[2:]...)), time.Minute)
	require.NotNil(t, cleared.Transmission, "the next goes when the first has gone")
	assert.Contains(t, cleared.Transmission.Text, "cross runway three four right")
}

// One stopped just past the line is still in front of the one at it.
func TestOneStoppedJustPastTheLineRoundTheEndIsAhead(t *testing.T) {
	_, said := crossing34ROn(t, eastOf34R(), seenFrom(skw5686, facingAt(39.859900, -104.685150, 191)))
	assert.Equal(t, "TEST123, hold short of runway three four right.", said.Text)
}
