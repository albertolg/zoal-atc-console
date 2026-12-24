package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Montreal's published area runs west to 80°W and Toronto's east to 78°W, so
// between the two lines both contain the aircraft and Toronto's is the
// smaller. A terminal area sits under both at the overlap, below 10,000 feet.
var (
	montreal = contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
	toronto = contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
		Role: contract.RoleCenter, FrequencyHz: 124025000,
	}
	terminalUnder = contract.StationView{
		ID: "CYKZ_APP", Facility: "CYKZ", Name: "TORONTO",
		Role: contract.RoleApproach, FrequencyHz: 133400000,
	}
)

func overlappingCentres(longitude, altitudeFt float64) []contract.StationView {
	var out []contract.StationView
	if longitude <= -78.9 && longitude >= -79.1 && altitudeFt <= 10000 {
		out = append(out, terminalUnder)
	}
	if longitude <= -78 {
		out = append(out, toronto)
	}
	if longitude >= -80 {
		out = append(out, montreal)
	}
	return out
}

func overlappingEnroute(t *testing.T) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			covering := overlappingCentres(longitude, altitudeFt)
			if len(covering) == 0 {
				return contract.StationView{}, false, nil
			}
			return covering[0], true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, _, longitude, altitudeFt float64) ([]contract.StationView, error) {
			return overlappingCentres(longitude, altitudeFt), nil
		}),
		Strips: departing(12000, 34000),
	}))
	require.NoError(t, err)
	h.Station(montreal)
	h.Tune(centreChannel).World(flying(-76, 34000, 270))
	_, err = h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	return h
}

// Airspace is delegated to one controller at a time, and an aircraft is handed
// off before it enters the next one's (FAA JO 7110.65 2-1-14, 5-4-5). Two
// centres' published areas overlapping is not a boundary: the aircraft stays
// with the one working it until its own area ends ahead.
func TestAnOverlappingCentreIsNotABoundary(t *testing.T) {
	h := overlappingEnroute(t)

	result, err := h.World(flying(-78.4, 34000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, centerState(t, h).HandedTo)

	// Under a minute from the end of its own area: handed on before it gets there.
	result, err = h.World(flying(-79.9, 34000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto")
}

// A terminal area under the centre is airspace delegated out of it, and is
// still the terminal controller's.
func TestATerminalAreaUnderTheOverlapIsStillTheTerminals(t *testing.T) {
	h := overlappingEnroute(t)

	result, err := h.World(flying(-79, 9000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact")
	assert.NotContains(t, result.Transmission.Text, "Toronto Center")
}

// The terminal area of the field the aircraft took off from handed it up; a
// centre does not hand it back down while it climbs through the top of that
// area. Out of Chengdu, Kunming said "radar contact, climb and maintain" and one
// second later "contact Chengdu Approach" (C64).
func TestTheTerminalAreaADepartureLeftDoesNotTakeItBack(t *testing.T) {
	origin := contract.StationView{
		ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA",
		Role: contract.RoleApproach, FrequencyHz: 135150000,
	}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
			if altitudeFt <= 20000 {
				return origin, true, nil
			}
			return montreal, true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, _, _, altitudeFt float64) ([]contract.StationView, error) {
			if altitudeFt <= 20000 {
				return []contract.StationView{origin, montreal}, nil
			}
			return []contract.StationView{montreal}, nil
		}),
		Strips: departing(12000, 34000),
	}))
	require.NoError(t, err)
	h.Station(montreal)
	h.Tune(centreChannel).World(flying(-76, 19000, 270))
	checkIn, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you, climbing flight level one nine zero")
	require.NoError(t, err)
	require.NotNil(t, checkIn.Transmission)
	assert.Contains(t, checkIn.Transmission.Text, "radar contact")

	result, err := h.World(flying(-76.05, 19500, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "Approach")
	}
	assert.Empty(t, centerState(t, h).HandedTo)
}
