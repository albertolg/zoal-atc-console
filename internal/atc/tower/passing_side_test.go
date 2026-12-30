package tower_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// besideTheLineOf22L is the hold line for 22L on Victor seven at O'Hare, which a taxi from
// the gates goes past and never over the runway.
func besideTheLineOf22L() contract.Surface {
	node := func(id string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	line := node("hold", 41.972170, -87.881172)
	line.Kind, line.Runway = contract.SurfaceRunwayHold, "22L"
	return contract.Surface{AirportID: "KORD", Name: "Chicago O'Hare Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "4R", LatitudeDeg: 41.9533624, LongitudeDeg: -87.8994235}, {Ident: "22L", LatitudeDeg: 41.9699153, LongitudeDeg: -87.8798039}}},
	}, Nodes: []contract.SurfaceNode{
		line, node("gates", 41.972603, -87.881178), node("east", 41.972721, -87.880803), node("far east", 41.973117, -87.880344),
		node("west", 41.972603, -87.881875), node("victor", 41.971712, -87.881171), node("victor east", 41.971711, -87.880743),
	}, Edges: []contract.SurfaceEdge{
		{From: "far east", To: "east"}, {From: "east", To: "gates"}, {From: "west", To: "gates"}, {From: "gates", To: "hold", Taxiway: "V7"},
		{From: "hold", To: "victor", Taxiway: "V7"}, {From: "victor", To: "victor east", Taxiway: "V"},
	}}
}

// The two that stood beside each other for 127 minutes.
var (
	rpa4393At22L = facingAt(41.972734, -87.880835, 240.3) // Stopped on its way to the line.
	aal1792At22L = facingAt(41.972602, -87.881675, 270)   // Pushed back toward it, facing away from the line.
)

func passing22L(t *testing.T, own contract.AircraftState, others ...contract.AircraftState) string {
	t.Helper()
	h, _ := towerAt28R(t, besideTheLineOf22L(), "crossing_request")
	lent := lentToCross("22L", "28R")
	payload, err := json.Marshal(map[string]any{
		"runway": "22L", "callsign": "TEST123", "purpose": "crossing", "destination": "28R",
		"passing": map[string]float64{"latitudeDeg": 41.97217, "longitudeDeg": -87.881172},
	})
	require.NoError(t, err)
	lent.Payload = payload
	_, err = h.Coordination(t.Context(), lent)
	require.NoError(t, err)
	said := checksIn(t, h.World(seenFrom(own, others...)))
	require.NotNil(t, said.Transmission)
	return said.Transmission.Text
}

// RPA4393 and AAL1792 were both going past the line, from the same side of it. Each was
// refused for the other until the flight ended.
func TestTwoOnTheSameSideOfTheLineDoNotBothWaitForTheOther(t *testing.T) {
	const past = "TEST123, proceed past the runway two two left hold line."
	assert.Equal(t, past, passing22L(t, rpa4393At22L, aal1792At22L))
	assert.Equal(t, past, passing22L(t, aal1792At22L, rpa4393At22L))
}

func TestOneStandingPastTheLineIsStillWaitedFor(t *testing.T) {
	const held = "TEST123, hold short of runway two two left."
	for name, own := range map[string]contract.AircraftState{
		"stopped short of it": rpa4393At22L, "facing away from it": aal1792At22L,
		"at it":                 facingAt(41.97222, -87.881173, 180),
		"over it by its length": facingAt(41.97190, -87.881171, 180), // Nearer the place beyond than the one behind.
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, held, passing22L(t, own, facingAt(41.971740, -87.881171, 0)), "at the end of Victor seven")
		})
	}
}
