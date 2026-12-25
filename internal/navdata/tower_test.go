package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// towerSquare is a box of side 2*halfDeg degrees centred on a point.
func towerSquare(latitude, longitude, halfDeg, floorFt, ceilingFt float64) navdata.Volume {
	return navdata.Volume{FloorFt: floorFt, CeilingFt: ceilingFt, Points: []navdata.Point{
		{LatitudeDeg: latitude - halfDeg, LongitudeDeg: longitude - halfDeg},
		{LatitudeDeg: latitude - halfDeg, LongitudeDeg: longitude + halfDeg},
		{LatitudeDeg: latitude + halfDeg, LongitudeDeg: longitude + halfDeg},
		{LatitudeDeg: latitude + halfDeg, LongitudeDeg: longitude - halfDeg},
	}}
}

func towerField(icao string, elevationFt float64, services ...navdata.Service) *navdata.Airport {
	airport := &navdata.Airport{ICAO: icao, Name: icao, LatitudeDeg: 19.44, LongitudeDeg: -99.07, ElevationFt: elevationFt}
	for index, service := range services {
		airport.Frequencies = append(airport.Frequencies, navdata.Frequency{
			Service: service, Hz: contract.FrequencyHz(118_000_000 + index*25_000),
		})
	}
	return airport
}

func tower(icao string, volumes ...navdata.Volume) navdata.Facility {
	return navdata.Facility{Name: icao, FacilityID: icao, ICAO: icao, Role: contract.RoleTower,
		Published: "twr", Airspace: volumes}
}

func byRole(facilities []navdata.Facility, icao string) map[contract.Role]navdata.Facility {
	out := map[contract.Role]navdata.Facility{}
	for _, facility := range facilities {
		if facility.ICAO == icao {
			out[facility.Role] = facility
		}
	}
	return out
}

// Mexico City: atc.dat files the TMA, 11,500 to 29,500 feet, under the tower.
// The field publishes approach and departure, so above the control zone the
// sky is theirs, and the tower keeps the zone.
func TestSkyFiledAboveATowerIsTheFieldsTerminalPositions(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"MMMX": towerField("MMMX", 7316, navdata.ServiceTower, navdata.ServiceApproach, navdata.ServiceDeparture),
	}
	zone := navdata.ControlledAirspace{Class: "CTR", Name: "MEXICO CTR", FloorFt: 0, CeilingFt: 9500,
		Points: towerSquare(19.44, -99.07, 0.3, 0, 0).Points}
	facilities := navdata.SplitTowers([]navdata.Facility{tower("MMMX",
		towerSquare(19.44, -99.07, 0.3, 0, 9500),
		towerSquare(19.8, -99.3, 0.9, 11500, 29500),
	)}, airports, []navdata.ControlledAirspace{zone})

	roles := byRole(facilities, "MMMX")
	require.Contains(t, roles, contract.RoleApproach)
	require.Contains(t, roles, contract.RoleDeparture)
	approach, tower := roles[contract.RoleApproach], roles[contract.RoleTower]
	assert.True(t, approach.Covers(20.39, -99.56, 23200), "AMX949 at FL232")
	assert.False(t, tower.Covers(20.39, -99.56, 23200))
	assert.True(t, tower.Covers(19.44, -99.07, 8500))
	assert.False(t, approach.Covers(19.44, -99.07, 8500))
}

// One polygon from the ground to FL600 over a field publishing only a tower:
// the tower keeps 5,000 feet above the field and nobody is given the rest, so
// the centre over it answers there.
func TestSkyAboveATowerOnlyFieldIsNobodys(t *testing.T) {
	airports := map[string]*navdata.Airport{"ZYJM": towerField("ZYJM", 262, navdata.ServiceTower)}
	facilities := navdata.SplitTowers([]navdata.Facility{tower("ZYJM",
		towerSquare(19.44, -99.07, 0.4, 0, 60000))}, airports, nil)

	require.Len(t, facilities, 1)
	assert.True(t, facilities[0].Covers(19.44, -99.07, 5000))
	assert.False(t, facilities[0].Covers(19.44, -99.07, 5300))
}

// A field that already has a terminal area keeps its centre above that area's
// ceiling, whatever atc.dat filed under the tower.
func TestSkyAboveATowerStopsAtTheTerminalAreasCeiling(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"LIRP": towerField("LIRP", 7, navdata.ServiceTower, navdata.ServiceApproach),
	}
	terminal := navdata.Facility{Name: "LIRP", FacilityID: "LIRP", ICAO: "LIRP",
		Role: contract.RoleApproach, Published: "airspace",
		Airspace: []navdata.Volume{towerSquare(19.44, -99.07, 0.5, 3000, 12500)}}
	facilities := navdata.SplitTowers([]navdata.Facility{
		terminal, tower("LIRP", towerSquare(19.44, -99.07, 0.4, 0, 21500)),
	}, airports, nil)

	var above []navdata.Facility
	for _, facility := range facilities {
		if facility.Published == "twr-above-zone" {
			above = append(above, facility)
		}
	}
	require.Len(t, above, 2, "approach, and departure worked by the approach")
	assert.True(t, above[0].Covers(19.44, -99.07, 12000))
	assert.False(t, above[0].Covers(19.44, -99.07, 13000), "above the terminal area is the centre's")
}

// A tower whose volumes stay within 5,000 feet of the field is not touched,
// whatever the control zone over it says.
func TestAnOrdinaryTowerIsLeftAlone(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"CYOW": towerField("CYOW", 374, navdata.ServiceTower, navdata.ServiceDeparture),
	}
	zone := navdata.ControlledAirspace{Class: "CTR", FloorFt: 0, CeilingFt: 2500,
		Points: towerSquare(19.44, -99.07, 0.3, 0, 0).Points}
	original := tower("CYOW", towerSquare(19.44, -99.07, 0.1, 0, 3000))
	facilities := navdata.SplitTowers([]navdata.Facility{original}, airports, []navdata.ControlledAirspace{zone})
	assert.Equal(t, []navdata.Facility{original}, facilities)
}

// A volume reaching further than any terminal area is not the terminal
// positions' above the zone, and where the "tower" has no field it is nobody's
// at any height: Algiers' ALGIERS CENTER SECTOR is filed under DAAA, which is
// no airport at all.
func TestAContinentalVolumeFiledAsATowerIsDropped(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"EGYP": towerField("EGYP", 244, navdata.ServiceTower, navdata.ServiceDeparture),
	}
	facilities := navdata.SplitTowers([]navdata.Facility{
		tower("EGYP", towerSquare(19.44, -99.07, 0.2, 0, 3000), towerSquare(19.44, -99.07, 2.5, 0, 50000)),
		tower("DAAA", towerSquare(36.7, 3.2, 3.0, 1000, 45000)),
	}, airports, nil)

	roles := byRole(facilities, "EGYP")
	assert.NotContains(t, roles, contract.RoleDeparture)
	require.Len(t, roles[contract.RoleTower].Airspace, 2, "the tower keeps its zone, however wide")
	role := roles[contract.RoleTower]
	assert.False(t, role.Covers(19.44, -99.07, 6000))
	assert.Empty(t, byRole(facilities, "DAAA")[contract.RoleTower].Airspace)
}
