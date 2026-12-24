package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func columnOver(floorFt float64, south, west, north, east float64) Volume {
	return Volume{FloorFt: floorFt, CeilingFt: 60000, Points: []Point{
		{LatitudeDeg: north, LongitudeDeg: west}, {LatitudeDeg: north, LongitudeDeg: east},
		{LatitudeDeg: south, LongitudeDeg: east}, {LatitudeDeg: south, LongitudeDeg: west},
	}}
}

// A centre is the state whose airports lie under it, its whole column rather
// than its floor; an oceanic area keeps the state its table says provides it.
func TestAFacilityIsTheStateItsAirportsAreIn(t *testing.T) {
	airports := map[string]*Airport{
		"EDDF": {ICAO: "EDDF", Country: "DEU Germany", LatitudeDeg: 50.03, LongitudeDeg: 8.57},
		"EDDK": {ICAO: "EDDK", Country: "DEU Germany", LatitudeDeg: 50.87, LongitudeDeg: 7.14},
		"ELLX": {ICAO: "ELLX", Country: "LUX Luxembourg", LatitudeDeg: 49.63, LongitudeDeg: 6.21},
		"XXXX": {ICAO: "XXXX", Country: "", LatitudeDeg: 50.5, LongitudeDeg: 7.5},
		"CYYZ": {ICAO: "CYYZ", Country: "CAN Canada", LatitudeDeg: 43.68, LongitudeDeg: -79.63},
	}
	facilities := []Facility{
		{FacilityID: "EDGG", Role: contract.RoleCenter, Airspace: []Volume{columnOver(0, 49, 5, 52, 10)}},
		// Upper airspace only, over the same fields.
		{FacilityID: "EDYY", Role: contract.RoleCenter, Airspace: []Volume{columnOver(24500, 49, 5, 52, 10)}},
		{FacilityID: "NONE", Role: contract.RoleCenter, Airspace: []Volume{columnOver(0, 0, -30, 5, -20)}},
		{FacilityID: "CZQX", Role: contract.RoleOceanic, Country: "CAN",
			Airspace: []Volume{columnOver(0, 49, 5, 52, 10)}},
		{FacilityID: "NOAIR", Role: contract.RoleCenter},
	}
	PlaceFacilities(facilities, airports)

	assert.Equal(t, "DEU", facilities[0].Country, "two German fields and one in Luxembourg")
	assert.Equal(t, "DEU", facilities[1].Country, "an upper centre is over its state's fields")
	assert.Empty(t, facilities[2].Country, "no airport under it says nothing")
	assert.Equal(t, "CAN", facilities[3].Country, "a country the table gives is kept")
	assert.Empty(t, facilities[4].Country)
}

func TestATieGoesTheSameWayEveryBuild(t *testing.T) {
	assert.Equal(t, "BEL", mostCommon(map[string]int{"NLD": 2, "BEL": 2, "LUX": 1}))
	assert.Empty(t, mostCommon(nil))
}

// Every built-in oceanic area names the state providing its service.
func TestEveryOceanicAreaNamesItsState(t *testing.T) {
	for _, facility := range oceanicFacilities() {
		assert.Len(t, facility.Country, 3, facility.FacilityID)
	}
	byID := map[string]string{}
	for _, facility := range oceanicFacilities() {
		byID[facility.FacilityID] = facility.Country
	}
	assert.Equal(t, "GBR", byID["EGGX"])
	assert.Equal(t, "USA", byID["KZWY"])
	assert.Equal(t, "CAN", byID["CZQX"])
}
