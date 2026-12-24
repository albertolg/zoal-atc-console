package oceanic

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

type boardFor string

func (boardFor) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (boardFor) Withdraw(context.Context, string, string) error     { return nil }
func (b boardFor) Strip(context.Context, string) (contract.Strip, bool, error) {
	return contract.Strip{FlightID: "f", DestinationICAO: string(b)}, true, nil
}

// Inbound to Auckland at FL390 Auckland Oceanic handed AC21 to Gisborne
// Approach (C72). The centre under the sky takes it instead.
func TestAnotherFieldsApproachGivesWayToTheCentreBeneath(t *testing.T) {
	gisborne := contract.StationView{ID: "NZGS_APP", Facility: "NZGS", Role: contract.RoleApproach, FrequencyHz: 118_200_000}
	centre := contract.StationView{ID: "NZZO_CTR", Facility: "NZZC", Role: contract.RoleCenter, FrequencyHz: 120_500_000}
	m := &Module{
		airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return gisborne, true, nil
		}),
		covering: contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
			return []contract.StationView{gisborne, centre}, nil
		}),
		strips: boardFor("NZAA"),
	}
	input := contract.Input{
		Flight:  contract.FlightView{ID: "f"},
		Station: contract.StationView{ID: "NZZO_OCA", Facility: "NZZO", Role: contract.RoleOceanic},
		World:   contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: -37.25, LongitudeDeg: 170.6, AltitudeFtMSL: 39000}},
	}
	next, known := m.owner(context.Background(), input, 39000)
	require.True(t, known)
	assert.Equal(t, "NZZO_CTR", next.ID)

	m.strips = boardFor("NZGS")
	next, known = m.owner(context.Background(), input, 39000)
	require.True(t, known)
	assert.Equal(t, "NZGS_APP", next.ID, "an arrival for Gisborne goes to Gisborne")
}
