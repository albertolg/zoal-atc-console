package center_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// hamiltonWithDeparture is Hamilton publishing a Departure position as well.
func hamiltonWithDeparture() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
		if airportID != "CYHM" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYHM_TWR", Facility: "CYHM", Name: "HAMILTON", Role: contract.RoleTower, FrequencyHz: 125000000},
			{ID: "CYHM_DEP", Facility: "CYHM", Name: "HAMILTON", Role: contract.RoleDeparture, FrequencyHz: 128175000},
		}, nil
	})
}

func checkingInClimbingOut(t *testing.T, departedFrom string) string {
	t.Helper()
	strip := contract.Strip{
		FlightID: "flight-1", Facility: departedFrom, Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYVR", AltitudeFt: 12000, SquawkCode: "1070", ClearanceID: "cx-1",
	}
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: &board{strip: strip}, Airports: fields(), Stations: hamiltonWithDeparture(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(2, 2500))
	result, err := h.Pilot(context.Background(), "Toronto centre, test one two three, climbing through two thousand five hundred")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission.Text
}

// A departure climbing out of a tower's zone that calls the centre belongs
// with Departure, not the tower it just left. Out of Ottawa at 2,500 feet,
// "Montreal Centre" was answered "contact Ottawa Tower one one eight point
// eight".
func TestADepartureCallingFromTheTowersZoneIsSentToDeparture(t *testing.T) {
	said := checkingInClimbingOut(t, "CYHM")
	assert.Contains(t, said, "contact Hamilton Departure one two eight point one seven five")
	assert.NotContains(t, said, "Tower")
}

// An aircraft that departed somewhere else and is in this tower's zone is the
// tower's.
func TestAnAircraftFromElsewhereInTheTowersZoneIsSentToTheTower(t *testing.T) {
	said := checkingInClimbingOut(t, "CYOW")
	assert.Contains(t, said, "contact Hamilton Tower")
}

// hamiltonTowerOnly is Hamilton publishing a tower and nothing else, the way
// Thunder Bay does.
func hamiltonTowerOnly() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
		if airportID != "CYHM" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYHM_TWR", Facility: "CYHM", Name: "HAMILTON", Role: contract.RoleTower, FrequencyHz: 125000000},
		}, nil
	})
}

// Out of Thunder Bay on 14 November AC4418 called Winnipeg Center at 1,500
// feet inside the tower's zone and was sent back to the tower three times. A
// field with no terminal radar is worked by the centre above it, and the
// centre takes its departure.
func TestADepartureFromATowerOnlyFieldIsTheCentres(t *testing.T) {
	strip := contract.Strip{
		FlightID: "flight-1", Facility: "CYHM", Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYVR", AltitudeFt: 12000, SquawkCode: "1070", ClearanceID: "cx-1",
	}
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: &board{strip: strip}, Airports: fields(), Stations: hamiltonTowerOnly(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(2, 1500))
	result, err := h.Pilot(context.Background(), "Toronto centre, test one two three, climbing through one thousand five hundred")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "Tower")
	assert.Contains(t, strings.ToLower(result.Transmission.Text), "radar contact")
}
