package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// thunderBay is CYQT as the dataset has it: a tower and a ground, under
// Winnipeg Center.
type thunderBay struct{ withApproach bool }

func (t *thunderBay) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	stations := []navdata.PublishedStation{
		{Airport: "CYQT", Role: contract.RoleTower, FrequencyHz: 118_100_000, Name: "CYQT Tower"},
		{Airport: "CYQT", Role: contract.RoleGround, FrequencyHz: 121_300_000, Name: "CYQT Ground"},
	}
	if t.withApproach {
		stations = append(stations, navdata.PublishedStation{
			Airport: "CYQT", Role: contract.RoleApproach, FrequencyHz: 119_300_000, Name: "CYQT Approach"})
	}
	return navdata.IdentifyStations(stations), nil
}

func (*thunderBay) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	if icao != "CYQT" {
		return nil, false, nil
	}
	return &navdata.Airport{ICAO: "CYQT", LatitudeDeg: 48.3719, LongitudeDeg: -89.3239, ElevationFt: 653}, true, nil
}

func (*thunderBay) CoveringFacilities(context.Context, float64, float64, float64) ([]navdata.Facility, error) {
	return []navdata.Facility{
		{Name: "WINNIPEG", FacilityID: "CZWG", Role: contract.RoleCenter, Frequencies: []contract.FrequencyHz{118_000_000}},
	}, nil
}

// Into Thunder Bay ACA122 got no approach, and out of it AC4418 was told
// "contact Departure" with nobody to contact: CYQT publishes neither. The
// centre over it is its approach and departure control, so both roles are
// bound to the centre's channel and worked by the centre.
func TestAFieldWithOnlyATowerIsWorkedFromTheCentreAboveIt(t *testing.T) {
	directory, err := NewDirectory(&thunderBay{}, DirectoryConfig{})
	require.NoError(t, err)
	stations, err := directory.At(context.Background(), "CYQT")
	require.NoError(t, err)

	bound := map[contract.Role]contract.StationView{}
	for _, station := range stations {
		if station.CombinedWith == contract.RoleCenter {
			bound[station.Role] = station
		}
	}
	require.Contains(t, bound, contract.RoleApproach)
	require.Contains(t, bound, contract.RoleDeparture)
	approach := bound[contract.RoleApproach]
	assert.Equal(t, "CYQT_CZWG_CTR_APP", approach.ID)
	assert.Equal(t, "CYQT", approach.Facility, "filed under the field it serves")
	assert.Equal(t, contract.FrequencyHz(118_000_000), approach.FrequencyHz)
	assert.Equal(t, "CZWG_CTR", directory.Host(context.Background(), "CYQT", approach.ID),
		"one controller, one voice")
	assert.Equal(t, "CYQT_CZWG_CTR_DEP", bound[contract.RoleDeparture].ID)
}

func TestAFieldWithItsOwnApproachIsLeftAlone(t *testing.T) {
	directory, err := NewDirectory(&thunderBay{withApproach: true}, DirectoryConfig{})
	require.NoError(t, err)
	stations, err := directory.At(context.Background(), "CYQT")
	require.NoError(t, err)
	for _, station := range stations {
		assert.NotEqual(t, contract.RoleCenter, station.CombinedWith, station.ID)
	}
}

// yampaValley is KHDN as the dataset has it: an AWOS and a CTAF, which are no
// controller's, under Denver Center on 120.475.
type yampaValley struct{ withDelivery bool }

func (y *yampaValley) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	if !y.withDelivery {
		return nil, nil
	}
	return navdata.IdentifyStations([]navdata.PublishedStation{
		{Airport: "KHDN", Role: contract.RoleDelivery, FrequencyHz: 127_000_000, Name: "KHDN Clearance"},
	}), nil
}

func (*yampaValley) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	if icao != "KHDN" {
		return nil, false, nil
	}
	return &navdata.Airport{ICAO: "KHDN", LatitudeDeg: 40.4812, LongitudeDeg: -107.2177, ElevationFt: 6602}, true, nil
}

func (*yampaValley) CoveringFacilities(context.Context, float64, float64, float64) ([]navdata.Facility, error) {
	return []navdata.Facility{
		{Name: "DENVER", FacilityID: "KZDV", Role: contract.RoleCenter, Frequencies: []contract.FrequencyHz{120_475_000}},
	}, nil
}

func (*yampaValley) EnrouteStations(context.Context, float64, float64, float64) ([]navdata.PublishedStation, error) {
	return navdata.IdentifyStations([]navdata.PublishedStation{
		{Airport: "KZDV", Role: contract.RoleCenter, FrequencyHz: 120_475_000, Name: "DENVER"},
	}), nil
}

// Parked at Yampa Valley, UAL762 asked Denver Center for an IFR clearance and
// was answered "go ahead with your request" and then "radar contact": KHDN
// publishes no position, and nothing on the centre's channel could clear
// anybody. At a field with no tower, the clearance is the centre's to give, so
// the field's Delivery is bound to the centre's channel and worked by it.
func TestAFieldWithNoTowerGetsItsClearanceFromTheCentreAboveIt(t *testing.T) {
	directory, err := NewDirectory(&yampaValley{}, DirectoryConfig{})
	require.NoError(t, err)
	stations, err := directory.At(context.Background(), "KHDN")
	require.NoError(t, err)

	require.Len(t, stations, 1)
	clearance := stations[0]
	assert.Equal(t, contract.RoleDelivery, clearance.Role)
	assert.Equal(t, "KHDN_KZDV_CTR_DEL", clearance.ID)
	assert.Equal(t, "KHDN", clearance.Facility, "filed under the field it serves")
	assert.Equal(t, contract.RoleCenter, clearance.CombinedWith)
	assert.Equal(t, contract.FrequencyHz(120_475_000), clearance.FrequencyHz)
	assert.Equal(t, "KZDV_CTR", directory.Host(context.Background(), "KHDN", clearance.ID),
		"one controller, one voice")
}

func TestAFieldWithNoTowerThatPublishesADeliveryKeepsIt(t *testing.T) {
	directory, err := NewDirectory(&yampaValley{withDelivery: true}, DirectoryConfig{})
	require.NoError(t, err)
	stations, err := directory.At(context.Background(), "KHDN")
	require.NoError(t, err)
	for _, station := range stations {
		assert.Empty(t, station.CombinedWith, station.ID)
	}
}

// Only the aircraft on the ground at the field is asking for its clearance.
// Airborne on the same channel, the pilot is calling the centre.
func TestTheCentresChannelIsTheClearanceOnlyOnTheGround(t *testing.T) {
	directory, err := NewDirectory(&yampaValley{}, DirectoryConfig{})
	require.NoError(t, err)

	parked := contract.AircraftState{LatitudeDeg: 40.4844, LongitudeDeg: -107.2205, AltitudeFtMSL: 6593, OnGround: true}
	station, found, err := directory.AddresseeAloft(context.Background(), "KHDN", 120_475_000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleDelivery, station.Role)
	assert.Equal(t, "KHDN_KZDV_CTR_DEL", station.ID)

	climbing := contract.AircraftState{LatitudeDeg: 40.52, LongitudeDeg: -107.15, AltitudeFtMSL: 11000}
	station, found, err = directory.AddresseeAloft(context.Background(), "KHDN", 120_475_000, climbing)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleCenter, station.Role)
	assert.Equal(t, "KZDV_CTR", station.ID)
}

// yampaValleyField adds where KHDN is, which is how a position at a field
// decides it still reaches an aircraft.
type yampaValleyField struct{ yampaValley }

func (*yampaValleyField) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return []navdata.AirportSummary{{ICAO: "KHDN", LatitudeDeg: 40.4812, LongitudeDeg: -107.2177}}, nil
}

// The clearance seat worked the flight on the ramp. Climbing out a few miles
// later on the same channel, the pilot is checking in with the centre, and the
// clearance seat does not reach them any more.
func TestTheClearanceSeatLetsGoOfTheAircraftOnceItIsAirborne(t *testing.T) {
	directory, err := NewDirectory(&yampaValleyField{}, DirectoryConfig{})
	require.NoError(t, err)

	parked := contract.AircraftState{LatitudeDeg: 40.4844, LongitudeDeg: -107.2205, AltitudeFtMSL: 6593, OnGround: true}
	_, found, err := directory.Reaches(context.Background(), "KHDN_KZDV_CTR_DEL", 120_475_000, parked)
	require.NoError(t, err)
	assert.True(t, found, "on the ramp it is still the clearance seat's")

	climbing := contract.AircraftState{LatitudeDeg: 40.52, LongitudeDeg: -107.15, AltitudeFtMSL: 9000, GroundspeedKts: 180}
	_, found, err = directory.Reaches(context.Background(), "KHDN_KZDV_CTR_DEL", 120_475_000, climbing)
	require.NoError(t, err)
	assert.False(t, found, "airborne the channel is the centre's")
}

// flakyThunderBay is Thunder Bay on a dataset that cannot answer the first
// time it is asked: a console started while navdata is still activating, or
// a Redis read that failed once.
type flakyThunderBay struct {
	thunderBay
	failures *int
}

func (f *flakyThunderBay) CoveringFacilities(ctx context.Context, lat, lon, alt float64) ([]navdata.Facility, error) {
	if *f.failures > 0 {
		*f.failures--
		return nil, errors.New("dataset not active yet")
	}
	return f.thunderBay.CoveringFacilities(ctx, lat, lon, alt)
}

// The centre over a field was remembered for the life of the process, and so
// was not finding one: a console that asked while it could not read the sky
// believed the field had no approach, no departure and no clearance seat for as
// long as it ran, while a console beside it that asked a moment later did.
func TestAFieldsOverlyingCentreIsNotForgottenForAFailedLookup(t *testing.T) {
	failures := 1
	directory, err := NewDirectory(&flakyThunderBay{failures: &failures}, DirectoryConfig{})
	require.NoError(t, err)

	overlying := func() int {
		stations, err := directory.At(context.Background(), "CYQT")
		require.NoError(t, err)
		n := 0
		for _, station := range stations {
			if station.CombinedWith == contract.RoleCenter {
				n++
			}
		}
		return n
	}
	_ = overlying()
	assert.Equal(t, 2, overlying(), "the lookup that failed was remembered as no centre at all")
}
