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

// chengdu is a field whose arrivals from AKDK each serve one direction:
// AKDK6K the 02s, AKDK2E the 20s.
var chengdu = contract.Airport{
	ICAO: "ZUUU", Name: "Chengdu Shuangliu Intl", Country: "CHN China",
	LatitudeDeg: 30.578, LongitudeDeg: 103.947,
	Procedures: []contract.Procedure{
		{Kind: contract.ProcedureSTAR, Ident: "AKDK6K", Runways: []string{"02L", "02R"}},
		{Kind: contract.ProcedureSTAR, Ident: "AKDK2E", Runways: []string{"20L", "20R"}},
		{Kind: contract.ProcedureSTAR, Ident: "MEXA2E", Runways: []string{"20L", "20R"}},
	},
}

func intoChengdu(t *testing.T, runway string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{ID: "ZPKM_CTR", Facility: "ZPKM", Name: "KUNMING",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "RKSI", Callsign: "TEST123", IFR: true,
			DestinationICAO: "ZUUU", Route: "NOPIK Y697 AKDIK AKDK6K", AltitudeFt: 38000,
			SquawkCode: "1621", ClearanceID: "cx-1", IssuedBy: "RKSI_DEL",
		}},
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return chengdu, icao == "ZUUU", nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "ZPKM_CTR", Facility: "ZPKM", Name: "KUNMING", FrequencyHz: centreChannel})
	near := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 31.9, LongitudeDeg: 103.9, AltitudeFtMSL: 38000, HeadingDeg: 180, GroundspeedKts: 450,
	}}
	h.Tune(centreChannel).World(near)
	_, err = h.Pilot(context.Background(), "Kunming centre, test one two three with you")
	require.NoError(t, err)
	return h
}

// Into Chengdu, AC21 filed AKDK6K, which serves 02L and 02R only, and Chengdu
// was landing 20L. A centre assigns the arrival that serves the runway in use,
// from the same entry point, and says which way it goes.
func TestAnArrivalThatDoesNotServeTheRunwayInUseIsAmended(t *testing.T) {
	h := intoChengdu(t, "20L")
	said := observed(t, h, contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 31.9, LongitudeDeg: 103.9, AltitudeFtMSL: 38000, HeadingDeg: 180, GroundspeedKts: 450,
	}})
	require.NotNil(t, said)
	assert.Equal(t, "TEST123, cleared via the AKDK2E arrival, landing south.", said.Text)
	assert.Equal(t, "AKDK2E", centerState(t, h).Arrival)
}

// The arrival filed is kept where it serves the runway in use, and said as it
// always was.
func TestAnArrivalThatServesTheRunwayInUseIsKept(t *testing.T) {
	h := intoChengdu(t, "02R")
	said := observed(t, h, contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 31.9, LongitudeDeg: 103.9, AltitudeFtMSL: 38000, HeadingDeg: 180, GroundspeedKts: 450,
	}})
	require.NotNil(t, said)
	assert.Equal(t, "TEST123, cleared via the AKDK6K arrival.", said.Text)
}
