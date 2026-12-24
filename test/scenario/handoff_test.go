package scenario_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const departureChannel contract.FrequencyHz = 128175000

// An aircraft leaving the ground changes hands, and the two halves of that are
// written in different packages that never see each other. This runs both
// production modules and carries the effect between them by hand.
func TestTowerHandsADepartureToDepartureControl(t *testing.T) {
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	stations := contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		}, nil
	})
	runways := scenario.NewRunways()

	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model: &sequence{turns: []judgement{{
			Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"},
		}}},
		Surfaces: surfaces, Runways: runways, Stations: stations,
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold25"))

	cleared, err := twr.Pilot(context.Background(), "holding short two five, ready for departure")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")

	// Airborne: Tower gives the runway back and sends them up.
	airborne := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 45.3283, LongitudeDeg: -75.6489, AltitudeFtMSL: 1500, HeadingDeg: 250,
	}}
	gone, err := twr.World(airborne).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, gone.Transmission)
	assert.Equal(t, "TEST123, contact Departure one two eight point one seven five.",
		gone.Transmission.Text)
	_, held := runways.Held("CYOW", "07/25")
	assert.False(t, held, "an airborne aircraft has finished with the runway")
	handoff := effect(t, gone.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleDeparture, handoff.To)

	// And Departure, which has never seen Tower's code, reads the runway out of
	// the same message.
	dep, err := scenario.New(departure.New(departure.Dependencies{
		Model: &sequence{turns: []judgement{{
			Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "5000"},
		}}},
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{
				ICAO: "CYOW", Name: "Ottawa",
				LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, TransitionAltitudeFt: 18000,
			}, true, nil
		}),
	}))
	require.NoError(t, err)
	dep.Station(contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", FrequencyHz: departureChannel})
	dep.Tune(departureChannel).World(airborne)

	expected, err := dep.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: handoff.Kind, From: handoff.From, To: handoff.To, Payload: handoff.Payload,
	})
	require.NoError(t, err)
	assert.Nil(t, expected.Transmission)
	assert.Equal(t, "departure_expects_this_aircraft", expected.NoActionReason)

	checked, err := dep.Pilot(context.Background(), "departure, passing one thousand five hundred for five thousand")
	require.NoError(t, err)
	require.NotNil(t, checked.Transmission)
	assert.Contains(t, checked.Transmission.Text, "radar contact")
}
