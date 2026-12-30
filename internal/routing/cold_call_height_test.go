package routing_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// fieldUnderSky is one airport, and who publishes what in the sky over it.
type fieldUnderSky struct {
	withSky
	fields []navdata.AirportSummary
}

func (f *fieldUnderSky) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return f.fields, nil
}

// coldCallTo is the station an airborne call nobody handed reaches.
func coldCallTo(t *testing.T, world *fieldUnderSky, channel contract.FrequencyHz, ownship contract.AircraftState) contract.StationView {
	t.Helper()
	d, err := routing.NewDirectory(world, routing.DirectoryConfig{})
	require.NoError(t, err)
	station, found, err := d.AddresseeAloft(context.Background(), "", channel, ownship)
	require.NoError(t, err)
	require.True(t, found)
	return station
}

// Sun Valley lists 118.05 as its departure, and Salt Lake Center works the same
// channel. SWA3141, UAL459 and three others called it between FL270 and FL350
// over Idaho and were answered by Sun Valley (#1204).
func TestAtCruiseTheCentreAnswersBeforeAFieldUnderneath(t *testing.T) {
	sunValley := &fieldUnderSky{
		withSky: withSky{
			published: dataset(navdata.PublishedStation{
				Airport: "KSUN", Role: contract.RoleDeparture, FrequencyHz: 118050000, Name: "SUN VALLEY DEP",
			}),
			sky: []navdata.PublishedStation{
				{Airport: "KZLC", Role: contract.RoleCenter, FrequencyHz: 118050000, Name: "SALT LAKE"},
			},
		},
		fields: []navdata.AirportSummary{{ICAO: "KSUN", LatitudeDeg: 43.504, LongitudeDeg: -114.296, ElevationFt: 5320,
			Frequencies: []navdata.Frequency{
				{Hz: 118050000, Service: navdata.ServiceDeparture, Name: "SUN VALLEY DEP"},
			}}},
	}
	assert.Equal(t, "KZLC", coldCallTo(t, sunValley, 118050000, at(43.6, -114.2, 33000)).Facility)
	assert.Equal(t, "KSUN", coldCallTo(t, sunValley, 118050000, at(43.6, -114.2, 11000)).Facility,
		"in the terminal area the field is who is called")

	sunValley.sky = nil
	assert.Equal(t, "KSUN", coldCallTo(t, sunValley, 118050000, at(43.6, -114.2, 33000)).Facility,
		"no centre works the channel here, so the field still answers")
}

// Nuevo Laredo publishes 118.3 as its tower and its approach. VTS2830 called it
// at 10,497 feet and reached the tower (#1181).
func TestAboveATowersZoneItsApproachAnswersTheSharedChannel(t *testing.T) {
	nuevoLaredo := &fieldUnderSky{
		withSky: withSky{published: dataset(
			navdata.PublishedStation{Airport: "MMNL", Role: contract.RoleTower, FrequencyHz: 118300000, Name: "TWR"},
			navdata.PublishedStation{Airport: "MMNL", Role: contract.RoleApproach, FrequencyHz: 118300000, Name: "APP"},
		)},
		fields: []navdata.AirportSummary{{ICAO: "MMNL", LatitudeDeg: 27.444, LongitudeDeg: -99.571, ElevationFt: 484,
			Frequencies: []navdata.Frequency{
				{Hz: 118300000, Service: navdata.ServiceTower, Name: "TWR"},
				{Hz: 118300000, Service: navdata.ServiceApproach, Name: "APP"},
			}}},
	}
	assert.Equal(t, contract.RoleApproach, coldCallTo(t, nuevoLaredo, 118300000, at(27.40, -99.75, 10497)).Role)
	assert.Equal(t, contract.RoleTower, coldCallTo(t, nuevoLaredo, 118300000, at(27.40, -99.75, 3000)).Role)
}

// A tower with nobody else on its channel answers at any height.
func TestATowerAloneOnItsChannelAnswersFromAboveItsZone(t *testing.T) {
	trudeau := &fieldUnderSky{
		withSky: withSky{published: dataset(
			navdata.PublishedStation{Airport: "CYUL", Role: contract.RoleTower, FrequencyHz: 119300000, Name: "MONTREAL TWR"},
		)},
		fields: []navdata.AirportSummary{{ICAO: "CYUL", LatitudeDeg: 45.4706, LongitudeDeg: -73.7408, ElevationFt: 118,
			Frequencies: []navdata.Frequency{{Hz: 119300000, Service: navdata.ServiceTower, Name: "MONTREAL TWR"}}}},
	}
	assert.Equal(t, contract.RoleTower, coldCallTo(t, trudeau, 119300000, at(45.5, -73.8, 9000)).Role)
}
