package delivery_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

const adamsGround contract.FrequencyHz = 121900000

// groundWorksDelivery is a field that publishes no Delivery: its Ground works
// clearance delivery on 121.9, as routing binds it. TBPB is one.
func groundWorksDelivery() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: adamsGround},
			{ID: "CYOW_GND_DEL", Facility: "CYOW", Role: contract.RoleDelivery, FrequencyHz: adamsGround,
				CombinedWith: contract.RoleGround},
		}, nil
	})
}

// At TBPB, Adams Ground on 121.9 works Delivery too, and AA1123 asking it to
// taxi was answered three times by the Delivery half: "unable, request taxi on
// this frequency". It is one controller; the call is Ground's to answer, and
// Delivery hands it over without a word.
func TestATaxiRequestOnACombinedGroundIsGroundsToAnswer(t *testing.T) {
	h := working(t, "CYOW", "CYOW_GND_DEL", delivery.Dependencies{
		Model:    judging("other_role", 0.93, nil),
		Airports: airports(), Stations: groundWorksDelivery(), Plans: nothingFiled(),
	})
	h.Station(contract.StationView{ID: "CYOW_GND_DEL", Facility: "CYOW", FrequencyHz: adamsGround})
	h.Tune(adamsGround)

	result, err := h.Pilot(context.Background(), "alfa alfa one one two three requesting taxi")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing said by the Delivery half")
	require.Len(t, result.Coordination, 1)
	call := result.Coordination[0]
	assert.Equal(t, contract.RoleGround, call.To)
	assert.Equal(t, "delivery.call_for_ground", call.Kind)
	var carried struct {
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(call.Payload, &carried))
	assert.Equal(t, "alfa alfa one one two three requesting taxi", carried.Text)
}
