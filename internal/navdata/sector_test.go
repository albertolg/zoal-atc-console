package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Denver Center as the files give it: one boundary, a flat list of channels.
// Hayden lists 120.475 as the centre to call there, Aspen 128.65; 132.225
// is listed by no field and is the centre's own, which is its high sectors.
func denver() navdata.Facility {
	return navdata.Facility{
		Name: "DENVER", FacilityID: "KZDV", Role: contract.RoleCenter,
		Frequencies: []contract.FrequencyHz{120475000, 128650000, 132225000},
		Airspace: []navdata.Volume{{FloorFt: 0, CeilingFt: 60000, Points: []navdata.Point{
			{LatitudeDeg: 37, LongitudeDeg: -110}, {LatitudeDeg: 42, LongitudeDeg: -110},
			{LatitudeDeg: 42, LongitudeDeg: -102}, {LatitudeDeg: 37, LongitudeDeg: -102},
		}}},
	}
}

func denverAirports() map[string]*navdata.Airport {
	return map[string]*navdata.Airport{
		"KHDN": {ICAO: "KHDN", LatitudeDeg: 40.48, LongitudeDeg: -107.22},
		"KASE": {ICAO: "KASE", LatitudeDeg: 39.22, LongitudeDeg: -106.87},
		// Outside the boundary: a field elsewhere listing the same channel
		// says nothing about Denver's sky.
		"KSLC": {ICAO: "KSLC", LatitudeDeg: 40.79, LongitudeDeg: -111.98},
	}
}

func sectoredDenver(t *testing.T) navdata.Facility {
	t.Helper()
	facilities := []navdata.Facility{denver()}
	placed := navdata.PlaceSectors(facilities, denverAirports(), map[string][]contract.FrequencyHz{
		"KHDN": {120475000},
		"KASE": {128650000, 128650000},
		"KSLC": {120475000},
		// A channel the centre does not list is not one of its sectors.
		"KEGE": {127100000},
	})
	require.Equal(t, 2, placed)
	return facilities[0]
}

func TestAFieldsCentreFrequencyIsASectorOfThatCentre(t *testing.T) {
	facility := sectoredDenver(t)

	assert.Equal(t, "KZDV_CTR_120475", facility.PositionID(120475000))
	assert.Equal(t, "KZDV_CTR_128650", facility.PositionID(128650000))
	assert.Equal(t, "KZDV_CTR", facility.PositionID(132225000), "a channel no field names is the centre's own")
	assert.Equal(t, contract.FrequencyHz(132225000), facility.Channel())
}

func TestTheSkyBelowTheCeilingIsWorkedByTheNearestFieldsSector(t *testing.T) {
	facility := sectoredDenver(t)

	id, channel := facility.PositionAt(40.4, -107.3, 12000)
	assert.Equal(t, "KZDV_CTR_120475", id, "near Hayden")
	assert.Equal(t, contract.FrequencyHz(120475000), channel)

	id, _ = facility.PositionAt(39.3, -106.9, 12000)
	assert.Equal(t, "KZDV_CTR_128650", id, "near Aspen")

	id, channel = facility.PositionAt(39.3, -106.9, 35000)
	assert.Equal(t, "KZDV_CTR", id, "above the low sectors the centre's own position")
	assert.Equal(t, contract.FrequencyHz(132225000), channel)

	id, _ = facility.PositionAt(37.2, -102.2, 12000)
	assert.Equal(t, "KZDV_CTR", id, "nowhere near a field that names a sector")
}

// A centre whose every channel some field names has no position of its own:
// its fields' sectors work all of its sky, at every level and distance.
func TestACentreOfOnlySectorsIsWorkedByThemAtEveryLevel(t *testing.T) {
	facility := denver()
	facility.Frequencies = []contract.FrequencyHz{120475000, 128650000}
	facilities := []navdata.Facility{facility}
	navdata.PlaceSectors(facilities, denverAirports(), map[string][]contract.FrequencyHz{
		"KHDN": {120475000}, "KASE": {128650000},
	})

	id, channel := facilities[0].PositionAt(37.2, -102.2, 39000)
	assert.Equal(t, "KZDV_CTR_128650", id)
	assert.Equal(t, contract.FrequencyHz(128650000), channel)
}

// A centre no field names is one position, exactly as before.
func TestACentreNoFieldNamesIsOnePosition(t *testing.T) {
	facility := denver()
	id, channel := facility.PositionAt(40.4, -107.3, 12000)
	assert.Equal(t, "KZDV_CTR", id)
	assert.Equal(t, contract.FrequencyHz(120475000), channel)
	assert.Equal(t, "KZDV_CTR", facility.PositionID(128650000))
}

// A channel a field publishes as somebody else's position stays theirs, and
// is never made a sector of the centre that also lists it.
func TestAChannelClaimedByATerminalIsNotASector(t *testing.T) {
	facility := denver()
	facility.ClaimedElsewhere = []contract.FrequencyHz{128650000}
	facilities := []navdata.Facility{facility}
	placed := navdata.PlaceSectors(facilities, denverAirports(), map[string][]contract.FrequencyHz{
		"KASE": {128650000},
	})
	assert.Zero(t, placed)
	assert.Equal(t, "KZDV_CTR", facilities[0].PositionID(128650000))
}
