package ground_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// besideTheRoute is a hold line for runway 25 on another taxiway, a hundred
// metres from A2 and as far from the route to 25.
var besideTheRoute = [2]float64{39.004700, -103.995100}

func complexGroundWithAnotherWayOn(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	surface := faaComplex()
	surface.Nodes = append(surface.Nodes, contract.SurfaceNode{
		ID: "FAA_COMPLEX_H25_WEST", Kind: contract.SurfaceRunwayHold, Runway: "25",
		LatitudeDeg: besideTheRoute[0], LongitudeDeg: besideTheRoute[1],
	})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			return surface, airport == "FAA-COMPLEX", nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.World(at("gate12"))
	_, err = h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.Equal(t, "14", groundState(t, h).Taxi.HoldShort, "14 is crossed on the way to 25")
	return h
}

// Stopped on its route short of a runway in the way, near a hold line for its
// departure runway on another taxiway, the aircraft has not arrived. Handing it
// to Tower as a departure would leave nobody able to cross it.
func TestAHoldLineOffTheRouteIsNotWhereTheAircraftArrived(t *testing.T) {
	h := complexGroundWithAnotherWayOn(t, taxiingToTwoFive())

	stopped, err := h.World(at("a2")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, stopped.Coordination, "not handed to Tower from the middle of its route")
	assert.Empty(t, groundState(t, h).OfferedToTower)

	// It still arrives at the line it was taxiing to.
	arrived, err := h.World(at("hold14")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, arrived.Coordination, 1)
	assert.Equal(t, "crossing", handoffPurpose(t, arrived.Coordination[0]))
}

// A pilot who took another way to the runway is handed over at whichever of its
// hold lines they stopped at.
func TestAnAircraftThatWentAnotherWayIsHandedOverWhereItStopped(t *testing.T) {
	h := complexGroundWithAnotherWayOn(t, taxiingToTwoFive())

	there := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: besideTheRoute[0], LongitudeDeg: besideTheRoute[1], OnGround: true,
	}}
	arrived, err := h.World(there).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, arrived.Coordination, 1)
	assert.Equal(t, "departure", handoffPurpose(t, arrived.Coordination[0]))
	assert.Equal(t, "25", groundState(t, h).OfferedToTower)
}

// An aircraft told to hold position for traffic stopped because it was told to,
// so stopping is not arrival wherever it is.
func TestAnAircraftHeldForTrafficHasNotArrived(t *testing.T) {
	h := complexGroundWithAnotherWayOn(t, taxiingToTwoFive())

	held, err := h.World(along(t, 80, true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	require.NotEmpty(t, groundState(t, h).SpacingHeld)

	// The same picture moved off the route: the traffic it was held for is
	// still just ahead, so Ground keeps holding it.
	there := along(t, 80, false)
	dLat, dLon := besideTheRoute[0]-there.Ownship.LatitudeDeg, besideTheRoute[1]-there.Ownship.LongitudeDeg
	there.Ownship.LatitudeDeg += dLat
	there.Ownship.LongitudeDeg += dLon
	there.Tracks[0].LatitudeDeg += dLat
	there.Tracks[0].LongitudeDeg += dLon
	stopped, err := h.World(there).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, stopped.Coordination)
	assert.Empty(t, groundState(t, h).OfferedToTower)
}

// groundOn is Ground at the field with this diagram, and the aircraft at its gate
// sent to this destination.
func groundOn(t *testing.T, surface contract.Surface, destination string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": destination}), Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			return surface, airport == "FAA-COMPLEX", nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.World(at("gate12"))
	_, err = h.Pilot(context.Background(), "taxi "+destination)
	require.NoError(t, err)
	require.NotNil(t, groundState(t, h).Taxi)
	return h
}

// lineOnTheWay is the field with a hold line for runway 25 at A2, two kilometres
// before the end of it, where the taxiway to the end meets an entry.
func lineOnTheWay() contract.Surface {
	surface := faaComplex()
	for i := range surface.Nodes {
		if surface.Nodes[i].ID == "FAA_COMPLEX_A2" {
			surface.Nodes[i].Kind, surface.Nodes[i].Name, surface.Nodes[i].Runway = contract.SurfaceRunwayHold, "", "25"
		}
	}
	return surface
}

func reported(t *testing.T, h *scenario.Harness, view contract.WorldView) contract.Outcome {
	t.Helper()
	result, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result.Outcome
}

// beforeTheEnd is the aircraft stopped this far short of the hold line for 25.
func beforeTheEnd(meters float64) contract.WorldView {
	view := facing(places["hold25"], places["a4"], places["hold25"], 0, -meters)
	view.Ownship.LatitudeDeg, view.Ownship.LongitudeDeg = view.Tracks[0].LatitudeDeg, view.Tracks[0].LongitudeDeg
	view.Tracks = nil
	return view
}

// At O'Hare SKW553U was held for traffic beside a hold line for 27L that its route
// went past, 1,400 metres before the end. It was handed to Tower there, and nobody
// told it to go on.
func TestAHoldLineTheRouteGoesPastIsNotWhereTheAircraftArrived(t *testing.T) {
	h := groundOn(t, lineOnTheWay(), "runway 25")
	require.Equal(t, "FAA_COMPLEX_H25", groundState(t, h).Taxi.DestinationNode)

	held := reported(t, h, along(t, 80, true))
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	waiting := reported(t, h, along(t, 300, false))
	assert.Empty(t, waiting.Coordination)
	assert.Nil(t, waiting.Transmission, "the hold has not been heard")
	heard(t, h, held.Transmission.ID)
	assert.Empty(t, reported(t, h, along(t, 80, false)).Coordination)
	assert.Empty(t, groundState(t, h).OfferedToTower)

	going := clearForLongEnough(t, h, along(t, 300, false))
	assert.Empty(t, going.Coordination)
	require.NotNil(t, going.Transmission)
	assert.Contains(t, going.Transmission.Text, "continue taxi")
	assert.Nil(t, reported(t, h, along(t, 300, false)).Transmission, "told once")

	// Stopped behind a line of others, and then moved up.
	assert.Empty(t, reported(t, h, beforeTheEnd(400)).Coordination)
	assert.Empty(t, reported(t, h, beforeTheEnd(200)).Coordination)
	arrived := reported(t, h, beforeTheEnd(100))
	require.Len(t, arrived.Coordination, 1)
	assert.Equal(t, "departure", handoffPurpose(t, arrived.Coordination[0]))
}

// The same line is where an aircraft that asked to depart from there arrives.
func TestAnIntersectionDepartureArrivesAtItsIntersection(t *testing.T) {
	h := groundOn(t, lineOnTheWay(), "runway 25 at alpha")
	require.Equal(t, "FAA_COMPLEX_A2", groundState(t, h).Taxi.DestinationNode)

	arrived := reported(t, h, at("a2"))
	require.Len(t, arrived.Coordination, 1)
	assert.Equal(t, "departure", handoffPurpose(t, arrived.Coordination[0]))
	assert.Contains(t, string(arrived.Coordination[0].Payload), `"intersection":"A"`)
}

// The hold line for the end can be on the far side of the runway, reached across it
// or round the end of it. The aircraft stops at the line on this side, and only Tower
// can take it from there.
func TestALineTheRouteCrossesTheDepartureRunwayFromIsAnArrival(t *testing.T) {
	for name, by := range map[string][][2]float64{
		"across it":         {{39.007500, -103.996500}},
		"round the far end": {{38.999000, -104.006500}, {39.001500, -104.007500}},
	} {
		t.Run(name, func(t *testing.T) {
			surface := lineOnTheWay()
			surface.Runways = surface.Runways[:1] // 14/32 lies across the way there, with no line on it
			surface.Edges = slices.DeleteFunc(surface.Edges, func(edge contract.SurfaceEdge) bool {
				return edge.From == "FAA_COMPLEX_A2" || edge.From == "FAA_COMPLEX_A4"
			})
			last := "FAA_COMPLEX_A2"
			for i, place := range by {
				id := fmt.Sprintf("D%d", i)
				surface.Nodes = append(surface.Nodes, contract.SurfaceNode{
					ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: place[0], LongitudeDeg: place[1],
				})
				surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: last, To: id, Taxiway: "D"})
				last = id
			}
			surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: last, To: "FAA_COMPLEX_H25", Taxiway: "D"})
			for i := range surface.Nodes {
				if surface.Nodes[i].ID == "FAA_COMPLEX_H25" {
					surface.Nodes[i].LatitudeDeg, surface.Nodes[i].LongitudeDeg = 39.016600, -103.973600
				}
			}
			h := groundOn(t, surface, "runway 25")
			require.Equal(t, "FAA_COMPLEX_H25", groundState(t, h).Taxi.DestinationNode)

			arrived := reported(t, h, at("a2"))
			require.Len(t, arrived.Coordination, 1)
			assert.Equal(t, contract.RoleTower, arrived.Coordination[0].To)
		})
	}
}
