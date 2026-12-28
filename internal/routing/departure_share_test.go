package routing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The positions O'Hare publishes for Departure, in its order. Its flows name the last
// for every runway.
var ohareDepartures = []contract.FrequencyHz{125000000, 125400000, 127400000}

func sharingDepartures(t *testing.T, staffed bool) (*routing.Directory, *held, *redisstore.CustodyStore) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	var stations []navdata.PublishedStation
	for _, hz := range ohareDepartures {
		stations = append(stations, navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: hz, Name: "Departure"})
	}
	load, custody := &held{}, redisstore.NewCustodyStore(client)
	cfg := routing.DirectoryConfig{Load: load, Handoffs: custody}
	if staffed {
		cfg.Staffing = redisstore.NewStaffingStore(client)
	}
	d, err := routing.NewDirectory(&arrivals{dataset(stations...)}, cfg)
	require.NoError(t, err)
	return d, load, custody
}

// In a simulated O'Hare every departure went to the one frequency the flows name. It was
// held for 85% of the time, a pilot waited 106 seconds to call on it, and the other two
// positions never opened (#1574).
func TestADepartureIsHandedToAQuietPositionWhereTheClearedOneIsFarBusier(t *testing.T) {
	for name, staffed := range map[string]bool{"every position open": false, "combined on the first": true} {
		t.Run(name, func(t *testing.T) {
			d, load, custody := sharingDepartures(t, staffed)
			ask := func(handoff bool) contract.FrequencyHz {
				t.Helper()
				station, _, err := d.Working(t.Context(), contract.SectorQuery{Flight: "a", Facility: "CYYZ", Role: contract.RoleDeparture,
					Handoff: handoff, Cleared: 127400000, At: offField(90, 2000, false)})
				require.NoError(t, err)
				return station.FrequencyHz
			}
			require.NoError(t, custody.Note(t.Context(), "a", contract.RoleTower, "CYYZ", "CYYZ_TWR"))

			load.set(map[contract.FrequencyHz]float64{127400000: 0.85, 125000000: 0.1, 125400000: 0.2})
			assert.EqualValues(t, 125000000, ask(true))
			load.set(map[contract.FrequencyHz]float64{127400000: 0.85, 125000000: 0.6, 125400000: 0.6})
			assert.EqualValues(t, 127400000, ask(true), "not much busier than the others")
			load.set(map[contract.FrequencyHz]float64{127400000: 0.45})
			assert.EqualValues(t, 127400000, ask(true), "not busy")

			load.fail = true
			assert.EqualValues(t, 127400000, ask(true), "nobody can say how busy")
		})
	}
}

// A clearance that names a frequency this field does not publish chooses nothing.
func TestADepartureClearedToNoPositionHereIsNotShared(t *testing.T) {
	d, _, _ := sharingDepartures(t, false)
	_, found, err := d.Working(t.Context(), contract.SectorQuery{Flight: "a", Facility: "CYYZ", Role: contract.RoleDeparture,
		Handoff: true, Cleared: 119900000, At: offField(90, 2000, false)})
	require.NoError(t, err)
	assert.False(t, found)
}
