package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// LaGuardia publishes 128.8 and 120.4 as "NEW YORK APP" and nothing as
// departure. New York's approach control works the departures on them, and it
// is called "New York Departure" by a departing pilot.
func TestAnApproachControlWithNoDeparturePositionWorksDeparturesToo(t *testing.T) {
	published := approachWorksDepartures([]PublishedStation{
		{Airport: "KLGA", Role: contract.RoleTower, FrequencyHz: 118700000, Name: "TWR"},
		{Airport: "KLGA", Role: contract.RoleApproach, FrequencyHz: 128800000, Name: "NEW YORK APP"},
		{Airport: "KLGA", Role: contract.RoleApproach, FrequencyHz: 120400000, Name: "NEW YORK APP"},
	})
	var departures []PublishedStation
	for _, station := range published {
		if station.Role == contract.RoleDeparture {
			departures = append(departures, station)
		}
	}
	require.Len(t, departures, 2)
	for _, station := range departures {
		assert.Equal(t, "NEW YORK DEP", station.Name)
		assert.Equal(t, ServiceDeparture, station.Service)
	}
	assert.Len(t, published, 5, "the approach positions are kept")
}

// A field that publishes its own departure position is left as it is.
func TestAPublishedDeparturePositionIsLeftAlone(t *testing.T) {
	stations := []PublishedStation{
		{Airport: "CYUL", Role: contract.RoleApproach, FrequencyHz: 118900000, Name: "MONTREAL ARR"},
		{Airport: "CYUL", Role: contract.RoleDeparture, FrequencyHz: 124650000, Name: "MONTREAL DEP"},
	}
	assert.Equal(t, stations, approachWorksDepartures(stations))
}

func TestADepartureIsNamedForTheApproachControlItIs(t *testing.T) {
	assert.Equal(t, "NEW YORK DEP", departureName("NEW YORK APP"))
	assert.Equal(t, "MONTREAL DEP", departureName("MONTREAL ARR"))
	// A spoken name stays spoken.
	assert.Equal(t, "Potomac Departure", departureName("Potomac Approach"))
	assert.Equal(t, "New York Departure", departureName("New York Approach"))
	assert.Equal(t, "Ottawa Departure", departureName("Ottawa Arrival"))
	assert.Equal(t, "LA GUARDIA Departure", departureName("LA GUARDIA"))
}

// The terminal airspace is the departure position's as well, so it can climb
// an aircraft it is working and knows when one has left.
func TestAnApproachOnlyFieldsTerminalAreaIsDeparturesToo(t *testing.T) {
	airports := map[string]*Airport{
		"CYOW": {
			ICAO: "CYOW", Name: "Ottawa", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692,
			Frequencies: []Frequency{
				{Hz: 118800000, Name: "TWR", Service: ServiceTower},
				{Hz: 135150000, Name: "OTTAWA APP", Service: ServiceApproach},
			},
		},
	}
	published := ParseControlledAirspace(`AC CTR
AN OTTAWA
AL GND
AH 3000 MSL
DP 45:50:00 N 076:10:00 W
DP 45:50:00 N 075:10:00 W
DP 44:50:00 N 075:10:00 W
DP 44:50:00 N 076:10:00 W

AC C
AN OTTAWA
AL 1500 MSL
AH 12500 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W
`)
	roles := map[contract.Role][]contract.FrequencyHz{}
	for _, facility := range TerminalFacilities(airports, published) {
		roles[facility.Role] = facility.Frequencies
	}
	assert.Equal(t, []contract.FrequencyHz{135150000}, roles[contract.RoleApproach])
	assert.Equal(t, []contract.FrequencyHz{135150000}, roles[contract.RoleDeparture])
}
