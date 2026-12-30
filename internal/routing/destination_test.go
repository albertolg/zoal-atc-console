package routing_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// filedTo is every flight's plan: filed to one field, or not filed.
type filedTo string

func (f filedTo) Get(context.Context, string) (flightplan.Plan, bool, error) {
	return flightplan.Plan{Destination: string(f)}, f != "", nil
}

const queenstownApproach contract.FrequencyHz = 125750000

// queenstownAndWanaka is Queenstown with its tower and approach, and Wanaka,
// 27 miles away with no tower, listing the same approach channel.
func queenstownAndWanaka(t *testing.T, filed routing.FiledPlans, sky ...navdata.PublishedStation) *routing.Directory {
	t.Helper()
	approach := navdata.Frequency{Hz: queenstownApproach, Service: navdata.ServiceApproach, Name: "QUEENSTOWN APP"}
	d, err := routing.NewDirectory(&fieldUnderSky{
		withSky: withSky{sky: sky, published: dataset(
			navdata.PublishedStation{Airport: "NZQN", Role: contract.RoleTower, FrequencyHz: 118100000, Name: "TWR"},
			navdata.PublishedStation{Airport: "NZQN", Role: contract.RoleApproach, FrequencyHz: queenstownApproach, Name: "QUEENSTOWN APP"},
			navdata.PublishedStation{Airport: "NZWF", Role: contract.RoleApproach, FrequencyHz: queenstownApproach, Name: "QUEENSTOWN APP"},
		)},
		fields: []navdata.AirportSummary{
			{ICAO: "NZQN", LatitudeDeg: -45.021, LongitudeDeg: 168.739, ElevationFt: 1171, Frequencies: []navdata.Frequency{
				{Hz: 118100000, Service: navdata.ServiceTower, Name: "TWR"}, approach}},
			{ICAO: "NZWF", LatitudeDeg: -44.722, LongitudeDeg: 169.246, ElevationFt: 1142, Frequencies: []navdata.Frequency{approach}},
		},
	}, routing.DirectoryConfig{Filed: filed})
	require.NoError(t, err)
	return d
}

// northOfWanaka is 23 miles from Wanaka and 44 from Queenstown.
func northOfWanaka(altitudeFt float64) contract.AircraftState { return at(-44.34, 169.2, altitudeFt) }

func calling(t *testing.T, d *routing.Directory, ownship contract.AircraftState) contract.StationView {
	t.Helper()
	station, found, err := d.Calling(context.Background(), nil, "flight-1", "NZWF", queenstownApproach, ownship)
	require.NoError(t, err)
	require.True(t, found)
	return station
}

// ANZ115, filed to Queenstown, called Queenstown Approach unannounced and was
// identified "northwest of Wanaka" and refused an approach there (#1452).
func TestAnUnannouncedCallIsPlacedAtTheFieldFiledTo(t *testing.T) {
	assert.Equal(t, "NZQN", calling(t, queenstownAndWanaka(t, filedTo("NZQN")), northOfWanaka(12000)).Facility)
	assert.Equal(t, "NZWF", calling(t, queenstownAndWanaka(t, filedTo("")), northOfWanaka(12000)).Facility,
		"with no plan the nearer field answers, as before")
	assert.Equal(t, "NZWF", calling(t, queenstownAndWanaka(t, filedTo("NZWF")), northOfWanaka(12000)).Facility)
	assert.Equal(t, "NZWF", calling(t, queenstownAndWanaka(t, filedTo("NZCH")), northOfWanaka(12000)).Facility,
		"filed to a field that does not publish the channel")
}

// Further out than a terminal area reaches, it is not that field being called.
func TestTheFieldFiledToAnswersOnlyWithinItsReach(t *testing.T) {
	d := queenstownAndWanaka(t, filedTo("NZQN"))
	station, found, err := d.Calling(context.Background(), nil, "flight-1", "", queenstownApproach, at(-43.6, 169.6, 12000))
	require.NoError(t, err)
	if found {
		assert.NotEqual(t, "NZQN", station.Facility)
	}
}

// At cruise a centre working the channel in that sky comes first, filed there or not.
func TestTheCentreStillAnswersAtCruiseOverTheFieldFiledTo(t *testing.T) {
	centre := navdata.PublishedStation{Airport: "NZZC", Role: contract.RoleCenter, FrequencyHz: queenstownApproach, Name: "CHRISTCHURCH"}
	d := queenstownAndWanaka(t, filedTo("NZQN"), centre)
	assert.Equal(t, "NZZC", calling(t, d, northOfWanaka(30000)).Facility)
	assert.Equal(t, "NZQN", calling(t, d, northOfWanaka(12000)).Facility)
}
