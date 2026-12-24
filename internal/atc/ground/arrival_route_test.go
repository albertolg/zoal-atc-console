package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// besideTheRoute is a hold line for runway 25 on another taxiway, a hundred
// metres from A2 and as far from the route to 25. CYOW has one like it: AC21,
// on Echo short of 07 and on its way to 32, stopped 118 metres from a hold line
// for 32 that its route never went near.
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

// Stopped on its route, short of the runway in the way, near a hold line for
// its departure runway on some other taxiway. It has not arrived anywhere, and
// handing it to Tower as a departure left the live aircraft with nobody able to
// cross it.
func TestAHoldLineOffTheRouteIsNotWhereTheAircraftArrived(t *testing.T) {
	h := complexGroundWithAnotherWayOn(t, taxiingToTwoFive())

	stopped, err := h.World(at("a2")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, stopped.Coordination, "not handed to Tower from the middle of its route")
	assert.Empty(t, groundState(t, h).OfferedToTower)

	// And it still arrives at the line it was taxiing to.
	arrived, err := h.World(at("hold14")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, arrived.Coordination, 1)
	assert.Equal(t, "crossing", handoffPurpose(t, arrived.Coordination[0]))
}

// A pilot who took another way to the runway is at a hold line for it, whichever
// one, and is still handed over.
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

// An aircraft Ground told to hold position for traffic stopped because it was
// told to, wherever it is.
func TestAnAircraftHeldForTrafficHasNotArrived(t *testing.T) {
	h := complexGroundWithAnotherWayOn(t, taxiingToTwoFive())

	held, err := h.World(along(t, 80, true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	require.NotEmpty(t, groundState(t, h).SpacingHeld)

	// Stopped off the route, with the traffic it was held for still just ahead:
	// the same picture moved, so Ground is still holding it rather than about
	// to send it on.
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
