package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// towerWorksGround is a field that publishes no Ground: its tower works ground
// control on 118.4, as routing binds it.
func towerWorksGround() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYYZ" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: "CYYZ_TWR", Facility: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118400000},
			{ID: "CYYZ_TWR_GND", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 118400000,
				CombinedWith: contract.RoleTower},
		}, nil
	})
}

// Into Hanoi, Delivery said "contact Ground one one eight point four", and
// 118.4 is Noi Bai Tower: there is no Ground there, and a pilot calls whoever
// answers a frequency by that position's name (D63).
func TestTheHandoffNamesTheTowerThatWorksGround(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYOW", "altitude_ft": "8000"},
	}}}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Weather: reporting(observedAt),
		Stations: towerWorksGround(),
	})
	_, clearance := issuedClearance(t, h, "IFR to CYOW, eight thousand")
	model.turns = append(model.turns, correctReadback(clearance))

	result, err := h.Pilot(context.Background(), "cleared to CYOW, eight thousand, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct. Contact Tower one one eight point four "+
		"when ready to taxi.", result.Transmission.Text)
}
