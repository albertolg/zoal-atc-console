//go:build xplane

// The tower split against the simulator's own files (#1203).
package navdata_test

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func liveTowerSplit(t *testing.T) ([]navdata.Facility, map[string]*navdata.Airport) {
	t.Helper()
	root := liveInstallation(t)
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	published := navdata.ParseControlledAirspace(readSource(t, root,
		"Custom Data", "airspaces", "airspace.txt"))
	facilities := navdata.BoundTerminals(navdata.ParseFacilities(readSource(t, root,
		"Custom Data", "1200 atc data", "Earth nav data", "atc.dat")), airports)
	facilities = append(facilities, navdata.TerminalFacilities(airports, published)...)
	return navdata.SplitTowers(facilities, airports, published), airports
}

func smallestAt(facilities []navdata.Facility, latitude, longitude, altitudeFt float64) (navdata.Facility, bool) {
	var covering []navdata.Facility
	for _, facility := range facilities {
		if facility.Covers(latitude, longitude, altitudeFt) {
			covering = append(covering, facility)
		}
	}
	if len(covering) == 0 {
		return navdata.Facility{}, false
	}
	sort.SliceStable(covering, func(i, j int) bool {
		return area(covering[i]) < area(covering[j])
	})
	return covering[0], true
}

func area(facility navdata.Facility) float64 {
	total := 0.0
	for _, volume := range facility.Airspace {
		minLat, maxLat, minLon, maxLon := 90.0, -90.0, 180.0, -180.0
		for _, point := range volume.Points {
			minLat, maxLat = min(minLat, point.LatitudeDeg), max(maxLat, point.LatitudeDeg)
			minLon, maxLon = min(minLon, point.LongitudeDeg), max(maxLon, point.LongitudeDeg)
		}
		total += (maxLat - minLat) * (maxLon - minLon)
	}
	return total
}

// AMX949 at FL232 inside the polygon atc.dat filed under Mexico City Tower,
// which is MEXICO TMA. It is the terminal position's, and the tower keeps the
// control zone.
func TestMexicoCityTMAIsApproachNotTower(t *testing.T) {
	facilities, airports := liveTowerSplit(t)

	owner, found := smallestAt(facilities, 20.39, -99.56, 23200)
	require.True(t, found)
	assert.Equal(t, "MMMX", owner.ICAO)
	assert.Contains(t, []contract.Role{contract.RoleApproach, contract.RoleDeparture}, owner.Role)

	mmmx := airports["MMMX"]
	owner, found = smallestAt(facilities, mmmx.LatitudeDeg, mmmx.LongitudeDeg, mmmx.ElevationFt+1500)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, owner.Role, "the zone is still the tower's")

	for _, facility := range facilities {
		if facility.Role != contract.RoleTower || facility.ICAO == "" {
			continue
		}
		field := airports[facility.ICAO]
		if field == nil {
			continue
		}
		for _, volume := range facility.Airspace {
			if volume.CeilingFt-field.ElevationFt > 5000 {
				t.Errorf("%s tower still reaches %.0f ft MSL", facility.ICAO, volume.CeilingFt)
			}
		}
	}
}

// Algiers' "tower" is a five-hundred-mile centre sector, and Jiamusi publishes
// only a tower: neither keeps the sky above its zone.
func TestATowerWithNoTerminalPositionOrAContinentalVolumeIsClipped(t *testing.T) {
	facilities, _ := liveTowerSplit(t)
	for _, facility := range facilities {
		switch facility.ICAO {
		case "DAAA", "ZYJM":
			if facility.Role == contract.RoleApproach || facility.Role == contract.RoleDeparture {
				assert.NotEqual(t, "twr-above-zone", facility.Published, "%s gained a terminal position", facility.ICAO)
			}
			if facility.Role == contract.RoleTower && facility.Published == "twr" {
				for _, volume := range facility.Airspace {
					assert.LessOrEqual(t, volume.CeilingFt, 10000.0, "%s tower", facility.ICAO)
				}
			}
		}
	}
}
