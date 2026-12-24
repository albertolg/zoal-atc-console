package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
)

// overlapping is the sky out of Incheon on 1 November, laid over Ottawa: a
// neighbour's approach volume (Osan's) is the smallest owner out to twenty
// miles below 14,500 feet, while this position's own controller, filed under
// the field across the way that publishes its channel (Gimpo's copy of Seoul),
// covers out to forty miles below 18,500. A centre is above and beyond both.
var (
	neighbour = contract.StationView{
		ID: "KOSA_APP", Facility: "KOSA", Name: "OSAN",
		Role: contract.RoleApproach, FrequencyHz: 127900000,
	}
	ownTwin = contract.StationView{
		ID: "CYND_APP", Facility: "CYND", Name: "OTTAWA",
		Role: contract.RoleApproach, FrequencyHz: 119050000,
	}
	centre = contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
)

func overlappingCovering(latitude, longitude, altitudeFt float64) []contract.StationView {
	miles := milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, latitude, longitude)
	var out []contract.StationView
	if miles <= 20 && altitudeFt <= 14500 {
		out = append(out, neighbour)
	}
	if miles <= 40 && altitudeFt <= 18500 {
		out = append(out, ownTwin)
	}
	return append(out, centre)
}

func overlapping() (contract.Airspace, contract.Jurisdictions) {
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			return overlappingCovering(latitude, longitude, altitudeFt)[0], true, nil
		}), contract.JurisdictionsFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) ([]contract.StationView, error) {
			return overlappingCovering(latitude, longitude, altitudeFt), nil
		})
}

// Airspace is delegated to one controller at a time, and an aircraft is handed
// off before it enters the next one's (FAA JO 7110.65 2-1-14, 5-4-5). A
// neighbour's volume overlapping this position's own is not a boundary.
func TestAnOverlappingNeighbourIsNotABoundary(t *testing.T) {
	airspace, covering := overlapping()
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: airspace, Jurisdictions: covering,
		Terminal: noneOfOttawas(), Stations: publishing(departureChannel),
		Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "Ottawa departure, test one two three, two thousand climbing")
	require.NoError(t, err)

	inside, err := h.World(out(15, 225, 9500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if inside.Transmission != nil {
		assert.NotContains(t, inside.Transmission.Text, "Osan")
		assert.NotContains(t, inside.Transmission.Text, "contact")
	}
	assert.Empty(t, departureState(t, h).HandedTo)

	// Out of its own sky altogether: handed to whoever's it is entering.
	beyond, err := h.World(out(45, 225, 12000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, beyond.Transmission)
	assert.Contains(t, beyond.Transmission.Text, "contact Montreal Center")
}

// Without the listing the smallest volume still decides, as before.
func TestWithoutJurisdictionsTheSmallestVolumeDecides(t *testing.T) {
	airspace, _ := overlapping()
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: airspace,
		Terminal: noneOfOttawas(), Stations: publishing(departureChannel),
		Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "Ottawa departure, test one two three, two thousand climbing")
	require.NoError(t, err)

	handed, err := h.World(out(15, 225, 9500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	assert.Contains(t, handed.Transmission.Text, "Osan")
}
