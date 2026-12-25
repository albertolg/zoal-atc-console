package center

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func bound(destination string) *Module {
	published := map[string][]contract.StationView{
		"NZAA": {{ID: "NZAA_APP", Facility: "NZAA", Role: contract.RoleApproach, Name: "APP", FrequencyHz: 124_300_000}},
		"KLAX": {{ID: "KLAX_APP", Facility: "KLAX", Role: contract.RoleApproach, Name: "SOCAL APP 1", FrequencyHz: 124_500_000}},
		"KTEB": {{ID: "KTEB_APP", Facility: "KTEB", Role: contract.RoleApproach, Name: "NEW YORK APP", FrequencyHz: 127_600_000}},
		"YBBN": {},
	}
	return &Module{
		stations: contract.StationsFunc(func(_ context.Context, id string) ([]contract.StationView, error) {
			return published[id], nil
		}),
		plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: destination, Route: "DCT"}, true, nil
		}),
	}
}

// Gisborne's approach does not work Auckland. SoCal, though published under
// Ontario, is LAX's own approach, and Newark's 127.6 is Teterboro's.
func TestAnArrivalIsHandedOnlyToAnApproachThatWorksItsDestination(t *testing.T) {
	input := contract.Input{Flight: contract.FlightView{ID: "f"}}
	gisborne := contract.StationView{Facility: "NZGS", Role: contract.RoleApproach, Name: "GISBORNE APPROACH", FrequencyHz: 118_200_000}
	assert.False(t, bound("NZAA").worksDestination(context.Background(), input, gisborne))

	ontario := contract.StationView{Facility: "KONT", Role: contract.RoleApproach, Name: "SOCAL APP/DEP", FrequencyHz: 135_400_000}
	assert.True(t, bound("KLAX").worksDestination(context.Background(), input, ontario), "one TRACON, published twice")

	newark := contract.StationView{Facility: "KEWR", Role: contract.RoleApproach, Name: "APP", FrequencyHz: 127_600_000}
	assert.True(t, bound("KTEB").worksDestination(context.Background(), input, newark), "the same channel")

	assert.True(t, bound("YBBN").worksDestination(context.Background(), input, gisborne),
		"a destination with no approach of its own is worked by the one over it")
}

func TestATerminalPositionIsNamedForItsFacility(t *testing.T) {
	assert.Equal(t, "SOCAL", terminalName("SOCAL APP 1"))
	assert.Equal(t, "SOCAL", terminalName("SOCAL APP/DEP"))
	assert.Equal(t, "NEW YORK", terminalName("NEW YORK DEP"))
	assert.Equal(t, "", terminalName("APP"))
}

// The rule applies from the centre's own levels, and not to an aircraft low
// enough to be crossing a neighbour's terminal area on the way.
func TestOnlyFromTheCentresLevelsIsAnotherFieldsApproachRefused(t *testing.T) {
	gisborne := contract.StationView{Facility: "NZGS", Role: contract.RoleApproach, Name: "GISBORNE APPROACH", FrequencyHz: 118_200_000}
	high := contract.Input{Flight: contract.FlightView{ID: "f"}, World: contract.WorldView{Ownship: contract.AircraftState{AltitudeFtMSL: 39000}}}
	low := contract.Input{Flight: contract.FlightView{ID: "f"}, World: contract.WorldView{Ownship: contract.AircraftState{AltitudeFtMSL: 8000}}}
	assert.True(t, bound("NZAA").notThisArrivals(context.Background(), high, gisborne))
	assert.False(t, bound("NZAA").notThisArrivals(context.Background(), low, gisborne))
}
