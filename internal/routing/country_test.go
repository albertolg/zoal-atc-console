package routing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// placed is Thunder Bay with the countries the dataset now carries: the
// field's own, and Winnipeg's from the airports under it.
type placed struct{ thunderBay }

func (*placed) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	return navdata.IdentifyStations([]navdata.PublishedStation{
		{Airport: "CYQT", Role: contract.RoleTower, FrequencyHz: 118_100_000, Name: "CYQT Tower", Country: "CAN"},
	}), nil
}

func (*placed) CoveringFacilities(context.Context, float64, float64, float64) ([]navdata.Facility, error) {
	return []navdata.Facility{{
		Name: "WINNIPEG", FacilityID: "CZWG", Role: contract.RoleCenter, Country: "CAN",
		Frequencies: []contract.FrequencyHz{118_000_000},
	}}, nil
}

// Every position routing hands a controller says which state it belongs to,
// so a centre, which has no airport record, knows whose order it works to
// (NAT-C1).
func TestAStationCarriesItsState(t *testing.T) {
	directory, err := NewDirectory(&placed{}, DirectoryConfig{})
	require.NoError(t, err)
	ctx := context.Background()

	stations, err := directory.At(ctx, "CYQT")
	require.NoError(t, err)
	require.NotEmpty(t, stations)
	for _, station := range stations {
		assert.Equal(t, "CAN", station.Country, station.ID)
		assert.Equal(t, contract.StandardCanada, station.Standard(), station.ID)
	}

	covering, err := directory.Covering(ctx, 48.4, -89.3, 30000)
	require.NoError(t, err)
	require.Len(t, covering, 1)
	assert.Equal(t, "CAN", covering[0].Country)
}
