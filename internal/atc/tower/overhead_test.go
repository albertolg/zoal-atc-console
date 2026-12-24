package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

const winnipegCenterChannel contract.FrequencyHz = 132_350_000

// towerAndGroundOnly is CYOW as Thunder Bay publishes itself: a tower and a
// ground, and no radar position of its own.
func towerAndGroundOnly() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		}, nil
	})
}

// underWinnipeg is the sky over the field: the tower's zone, and the centre
// from the ground up.
func underWinnipeg() contract.Jurisdictions {
	return contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CZWG_CTR", Facility: "CZWG", Name: "WINNIPEG", Role: contract.RoleCenter, FrequencyHz: winnipegCenterChannel},
		}, nil
	})
}

// Where routing binds the field's Departure to the centre's channel, Tower
// hands a departure to that seat, and names it the way the pilot will hear it
// answered: by the centre.
func TestADepartureSeatWorkedByTheCentreIsNamedByTheCentre(t *testing.T) {
	seat := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_CZWG_CTR_DEP", Facility: "CYOW", Name: "WINNIPEG", Role: contract.RoleDeparture,
				FrequencyHz: winnipegCenterChannel, CombinedWith: contract.RoleCenter},
		}, nil
	})
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: seat,
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
	})
	h.World(holdingAs("A320"))
	_, err := h.Pilot(context.Background(), "tower, test one two three, holding short two five, ready")
	require.NoError(t, err)

	h.World(lifted())
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Winnipeg Center one three two point three five")
	assert.Equal(t, string(contract.RoleDeparture), towerState(t, h).HandedTo)
	assert.Equal(t, "CYOW_CZWG_CTR_DEP", result.Coordination[len(result.Coordination)-1].StationID)
}

// Out of Thunder Bay on 14 November Tower told AC4418 "contact Departure"
// with no frequency: the field publishes no Departure. The departure goes to
// the centre over the field, by name and on its channel.
func TestADepartureFromATowerOnlyFieldIsHandedToTheCentreOverIt(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: towerAndGroundOnly(),
		Weather:       reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:          categories(),
		Jurisdictions: underWinnipeg(),
	})
	h.World(holdingAs("A320"))
	cleared, err := h.Pilot(context.Background(), "tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")

	h.World(lifted())
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Winnipeg Center one three two point three five")
	assert.NotContains(t, result.Transmission.Text, "Departure")
	assert.Equal(t, string(contract.RoleCenter), towerState(t, h).HandedTo)
	require.NotEmpty(t, result.Coordination)
	assert.Equal(t, "CZWG_CTR", result.Coordination[len(result.Coordination)-1].StationID,
		"the centre is told the aircraft is its own")
}
