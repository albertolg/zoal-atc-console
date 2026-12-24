package activation_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// towerWorkingTwo is Ottawa Tower working an arrival in distress, flight-a,
// and a departure lined up on its runway, flight-b.
func towerWorkingTwo(t *testing.T) (*activation.Worker, *streams) {
	t.Helper()
	known := flights{
		"flight-a": {
			ID: "flight-a", Callsign: "TEST123", AirportID: "CYOW",
			ActiveFrequencyHz: towerChannel, ObservedAt: flying,
			Ownship: contract.AircraftState{LatitudeDeg: 45.30, LongitudeDeg: -75.60, AltitudeFtMSL: 1800},
		},
		"flight-b": {
			ID: "flight-b", Callsign: "JZA456", AirportID: "CYOW",
			ActiveFrequencyHz: towerChannel, ObservedAt: flying,
			Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true},
		},
	}
	worker, out, _, _ := consoleOver(t, known, pictures{}, &stations{
		published: map[contract.Role]contract.StationView{
			contract.RoleTower: {ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		},
		airspace: contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Role: contract.RoleCenter, FrequencyHz: centreChannel},
		owned:    true,
	})
	return worker, out
}

// A tower is one person working every aircraft on its runway. A mayday on
// final is the reason to speak to the departure lined up on it, and the
// position does so by telling itself, about that flight (#1321).
func TestAPositionCanTellItselfAboutAnotherFlight(t *testing.T) {
	worker, out := towerWorkingTwo(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
		outcome(contract.RoleTower, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "tower.emergency_traffic", From: contract.RoleTower, To: contract.RoleTower,
			FlightID: "flight-b", Payload: []byte(`{"runway":"07/25","callsign":"TEST123"}`),
		}}})))

	inputs := out.inputs(t, contract.RoleTower)
	require.Len(t, inputs, 1)
	input := inputs[0]
	assert.Equal(t, "flight-b", input.Flight.ID, "delivered about the flight it named")
	assert.Equal(t, "JZA456", input.Flight.Callsign)
	assert.True(t, input.World.Ownship.OnGround, "with that flight's own world")
	assert.Equal(t, "CYOW_TWR", input.Station.ID)
	require.NotNil(t, input.Coordination)
	assert.Equal(t, "tower.emergency_traffic", input.Coordination.Kind)
	assert.NoError(t, input.Validate())
}

// About another aircraft a position may only tell itself. Anything else is
// one controller deciding for a second aircraft through somebody else's seat.
func TestCoordinationAboutAnotherFlightToAnotherRoleIsDropped(t *testing.T) {
	worker, out := towerWorkingTwo(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower",
		outcome(contract.RoleTower, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "tower.emergency_traffic", From: contract.RoleTower, To: contract.RoleGround,
			FlightID: "flight-b",
		}}})))

	assert.Empty(t, out.inputs(t, contract.RoleGround))
	assert.Empty(t, out.inputs(t, contract.RoleTower))
}
