package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	minneapolisChannel contract.FrequencyHz = 118_050_000
	winnipegChannel    contract.FrequencyHz = 118_000_000
)

// stackedOverLakeSuperior is two centres one above the other: Winnipeg's sky
// up to FL150, Minneapolis's above it.
func stackedOverLakeSuperior() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
		if altitudeFt <= 15000 {
			return contract.StationView{ID: "CZWG_CTR", Facility: "CZWG", Name: "WINNIPEG",
				Role: contract.RoleCenter, FrequencyHz: winnipegChannel}, true, nil
		}
		return contract.StationView{ID: "KZMP_CTR", Facility: "KZMP", Name: "MINNEAPOLIS",
			Role: contract.RoleCenter, FrequencyHz: minneapolisChannel}, true, nil
	})
}

// Into Thunder Bay on 14 November Minneapolis cleared ACA122 down and never
// handed it to Winnipeg: between the two the boundary was a level, and the
// look-ahead projected the aircraft at the level it was passing, so every
// point ahead was still Minneapolis's. It left by descending, its observations
// went to Winnipeg from then on, and the pilot changed frequency on their own
// (C78). The aircraft is handed on before it descends out, toward the level
// it was sent to.
func TestADescentOutOfTheSkyIsHandedOnBeforeItLeaves(t *testing.T) {
	strip := contract.Strip{
		FlightID: "flight-1", Facility: "CYYZ", Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYQT", AltitudeFt: 5000, SquawkCode: "1070", ClearanceID: "cx-1",
	}
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: stackedOverLakeSuperior(), Strips: &board{strip: strip},
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "KZMP_CTR", Facility: "KZMP", Name: "MINNEAPOLIS", FrequencyHz: minneapolisChannel})
	cruising := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 47.9, LongitudeDeg: -88.2, AltitudeFtMSL: 24000, HeadingDeg: 300, GroundspeedKts: 400,
	}}
	h.Tune(minneapolisChannel).World(cruising)
	_, err = h.Pilot(context.Background(), "Minneapolis centre, test one two three, descending")
	require.NoError(t, err)

	descending := cruising
	descending.Ownship.AltitudeFtMSL = 17000
	result, err := h.Advance(flown).World(descending).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	offered := false
	for _, effect := range result.Coordination {
		if effect.StationID == "CZWG_CTR" {
			offered = true
		}
	}
	assert.True(t, offered, "Winnipeg is offered the aircraft while it is still in Minneapolis's sky")
}
