package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

var lookupAirports = map[string]contract.Airport{
	"CYOW": {ICAO: "CYOW", City: "Ottawa", LatitudeDeg: 45.32, LongitudeDeg: -75.67, ElevationFt: 374},
	"CYUL": {ICAO: "CYUL", City: "Montreal", LatitudeDeg: 45.47, LongitudeDeg: -73.74, ElevationFt: 118},
}

// lookingUp is Center east of Ottawa with every display a lookup reads.
func lookingUp(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	temperature := 7
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			airport, found := lookupAirports[icao]
			return airport, found, nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, icao string) (contract.Observation, bool, error) {
			if icao != "CYUL" {
				return contract.Observation{}, false, nil
			}
			return contract.Observation{Station: "CYUL", ObservedAt: time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC),
				Wind: contract.Wind{DirectionDeg: 240, SpeedKts: 12}, VisibilityMeters: 24140, TemperatureC: &temperature,
				AltimeterInHg: 29.88, AltimeterUnit: contract.PressureInHg}, true, nil
		}),
		Stations: contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
			if icao != "CYOW" {
				return nil, nil
			}
			return []contract.StationView{{ID: "CYOW_TWR", Facility: "CYOW", Name: "OTTAWA TOWER",
				Role: contract.RoleTower, FrequencyHz: 118_700_000}}, nil
		}),
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			if ident != "EPH" {
				return contract.Fix{}, false, nil
			}
			return contract.Fix{Ident: "EPH", LatitudeDeg: 45.5, LongitudeDeg: -72.0}, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))
	return h
}

func lookUp(t *testing.T, named ...string) (*unplacedModel, *contract.Transmission) {
	t.Helper()
	model := &unplacedModel{intent: "off_procedure", facts: named}
	h := lookingUp(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, a question")
	require.NoError(t, err)
	return model, scenario.AnswerNow(t, h, heard)
}

// Another field's weather is on another display, not "unable".
func TestCenterLooksUpAnotherFieldsWeather(t *testing.T) {
	model, answered := lookUp(t, "field_weather:CYUL")
	assert.Contains(t, answered.Text, "Montreal weather at one one zero zero zulu, wind two four zero at one two")
	assert.Contains(t, answered.Text, "altimeter two niner eight eight")
	assert.Contains(t, model.asked[contract.ModelTaskAnswer], `"key":"field_weather"`)
}

func TestCenterLooksUpHowFarAPlaceIs(t *testing.T) {
	_, toField := lookUp(t, "distance_to:CYOW")
	assert.Contains(t, toField.Text, "miles east of Ottawa, about")
	_, toFix := lookUp(t, "distance_to:EPH")
	assert.Contains(t, toFix.Text, "miles west of EPH")
}

func TestCenterLooksUpAnotherFacilitysFrequency(t *testing.T) {
	_, answered := lookUp(t, "facility_frequency:CYOW:tower")
	assert.Contains(t, answered.Text, "Ottawa Tower is on one one eight")
}

func TestCenterLooksUpAFieldElevation(t *testing.T) {
	_, answered := lookUp(t, "field_elevation:CYOW")
	assert.Contains(t, answered.Text, "Ottawa field elevation three seven four feet")
}

// A lookup whose value is not there drops out rather than being guessed: Ottawa
// reports no weather here, so the pilot is asked for their request.
func TestALookupWithNothingBehindItIsNotSaid(t *testing.T) {
	_, answered := lookUp(t, "field_weather:CYOW")
	assert.NotContains(t, answered.Text, "Ottawa weather")
}

// A field the dataset does not know is never looked up.
func TestALookupOutsideTheDatasetIsRefused(t *testing.T) {
	_, answered := lookUp(t, "field_weather:KXYZ")
	assert.NotContains(t, answered.Text, "weather")
}
