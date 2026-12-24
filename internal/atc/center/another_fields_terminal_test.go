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

// Inbound to Tenerife South on 30 November, 30893 crossed TERTO at FL340 out of
// Casablanca's centre into the Canaries'. atc.dat files Gran Canaria's "tracon"
// from 1,000 feet to FL460 and three hundred miles out over the whole of the
// Canaries, so the smallest volume past the boundary was an approach that works
// nothing of Tenerife South's. Casablanca looked for a centre ahead, found that
// approach, and never handed the aircraft on; once across, nobody spoke to it,
// and no descent was ever given (C95).
//
// Here Montreal's area ends at 78°W; west of it Toronto's centre lies under an
// approach for another field, published from 1,000 feet to FL460.
var (
	otherFieldsTerminal = contract.StationView{
		ID: "CYKF_APP", Facility: "CYKF", Name: "KITCHENER APPROACH",
		Role: contract.RoleApproach, FrequencyHz: 121300000,
	}
	torontoUnder = contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
		Role: contract.RoleCenter, FrequencyHz: 119300000,
	}
)

func pastTheBoundary(longitude, altitudeFt float64) []contract.StationView {
	if longitude >= -78 {
		return []contract.StationView{montreal}
	}
	var out []contract.StationView
	if altitudeFt >= 1000 && altitudeFt <= 46000 {
		out = append(out, otherFieldsTerminal)
	}
	return append(out, torontoUnder)
}

func underAnotherFieldsTerminal(t *testing.T, destination string) *scenario.Harness {
	t.Helper()
	published := map[string][]contract.StationView{
		"CYHM": {{ID: "CYHM_APP", Facility: "CYHM", Role: contract.RoleApproach, Name: "HAMILTON APPROACH", FrequencyHz: 127700000}},
		"CYKF": {otherFieldsTerminal},
	}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			return pastTheBoundary(longitude, altitudeFt)[0], true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, _, longitude, altitudeFt float64) ([]contract.StationView, error) {
			return pastTheBoundary(longitude, altitudeFt), nil
		}),
		Stations: contract.StationsFunc(func(_ context.Context, id string) ([]contract.StationView, error) {
			return published[id], nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: destination, Route: "DCT"}, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(montreal)
	h.Tune(centreChannel).World(flying(-76, 34000, 270))
	_, err = h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	return h
}

// Another field's terminal area at the centre's levels is not the sky past the
// boundary: the centre under it is, and the aircraft is handed to that centre
// before it gets there (FAA JO 7110.65 5-4-5).
func TestAnotherFieldsTerminalAreaDoesNotHideTheNextCentre(t *testing.T) {
	h := underAnotherFieldsTerminal(t, "CYHM")

	result, err := h.World(flying(-77.9, 34000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "handed on before the boundary")
	assert.Contains(t, result.Transmission.Text, "contact Toronto")
	assert.NotContains(t, result.Transmission.Text, "Kitchener")
}

// Across the boundary, still on this frequency, the aircraft is handed to the
// centre whose sky it is in rather than left with nobody.
func TestAnAircraftAlreadyAcrossIsHandedToTheCentreUnderTheTerminal(t *testing.T) {
	h := underAnotherFieldsTerminal(t, "CYHM")

	result, err := h.World(flying(-78.5, 34000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto")
}
