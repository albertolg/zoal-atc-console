package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A large field splits a role across several positions and publishes the split
// in their names. Which of them works this aircraft is a fact about the
// facility, answered by `contract.Sectors` and not by this controller — Ground
// asks and says the number, exactly as it says a runway in use it did not pick.

const (
	towerSouth contract.FrequencyHz = 118350000
	towerNorth contract.FrequencyHz = 118700000
)

// twoTowers publishes the field with a north and a south tower, which is
// Toronto's real shape.
func twoTowers() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "FAA-COMPLEX" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "FAA_COMPLEX_TWR_S", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerSouth, Name: "Tower South"},
			{ID: "FAA_COMPLEX_TWR_N", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerNorth, Name: "Tower North"},
		}, nil
	})
}

func sectorWorking(station string, channel contract.FrequencyHz) contract.Sectors {
	return contract.SectorsFunc(func(_ context.Context, _ string, role contract.Role,
		_ contract.AircraftState) (contract.StationView, bool, error) {
		if role != contract.RoleTower {
			return contract.StationView{}, false, nil
		}
		return contract.StationView{
			ID: station, Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: channel,
		}, true, nil
	})
}

func splitField(t *testing.T, sectors contract.Sectors) *scenario.Harness {
	t.Helper()
	h := groundGiven(t, ground.Dependencies{
		Model: departingFrom14(), Surfaces: surfaces(), Stations: twoTowers(), Sectors: sectors,
	})
	taxiToHold14(t, h)
	return h
}

// The handoff names the tower that works this end of the field.
func TestTheHandoffNamesTheSectorThatWorksTheAircraft(t *testing.T) {
	h := splitField(t, sectorWorking("FAA_COMPLEX_TWR_N", towerNorth))

	assert.Contains(t, takenByTower(t, h).Text, "contact Tower one one eight point seven",
		"Tower South is what the field published first, and is not this aircraft's")
}

// With no answer the pilot still gets a number, because a pilot given none is
// the only one who cannot act on it. It is the first published.
func TestTheHandoffFallsBackToTheFirstPublished(t *testing.T) {
	quiet := contract.SectorsFunc(func(_ context.Context, _ string, _ contract.Role,
		_ contract.AircraftState) (contract.StationView, bool, error) {
		return contract.StationView{}, false, nil
	})
	h := splitField(t, quiet)

	assert.Contains(t, takenByTower(t, h).Text, "contact Tower one one eight point three five")
}

// And a console with no sector answer at all behaves exactly as it did before
// this existed.
func TestNoSectorPortIsTheOldBehaviour(t *testing.T) {
	h := splitField(t, nil)

	assert.Contains(t, takenByTower(t, h).Text, "contact Tower one one eight point three five")
}
