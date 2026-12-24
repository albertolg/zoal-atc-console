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

func toOttawa(t *testing.T, model contract.LanguageModel, observed *contract.Observation, atis bool) *scenario.Harness {
	t.Helper()
	deps := center.Dependencies{
		Model: model, Airspace: airspace(),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Origin: "KSEA", Destination: "CYOW", CruiseAltitudeFt: 39000}, true, nil
		}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: icao, Name: "Ottawa Macdonald-Cartier Intl", City: "Ottawa"}, icao == "CYOW", nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, icao string) (contract.Observation, bool, error) {
			if observed == nil || icao != "CYOW" {
				return contract.Observation{}, false, nil
			}
			return *observed, true, nil
		}),
	}
	if atis {
		deps.Information = contract.ATISFunc(func(_ context.Context, icao string) (contract.Broadcast, bool, error) {
			return contract.Broadcast{Facility: icao, FrequencyHz: 121150000}, icao == "CYOW", nil
		})
	}
	h, err := scenario.New(center.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))
	return h
}

func ottawaObservation() *contract.Observation {
	temperature := 5
	return &contract.Observation{
		Station: "CYOW", ObservedAt: time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC),
		Wind:             contract.Wind{DirectionDeg: 250, SpeedKts: 10},
		VisibilityMeters: 24140,
		Clouds:           []contract.CloudLayer{{Cover: "FEW", BaseFtAGL: 2500}, {Cover: "BKN", BaseFtAGL: 4000}, {Cover: "OVC", BaseFtAGL: 9000}},
		TemperatureC:     &temperature, AltimeterInHg: 29.92, AltimeterUnit: contract.PressureInHg,
		Raw: "CYOW 011100Z 25010KT 15SM FEW025 BKN040 OVC090 05/M01 A2992",
	}
}

// Toronto Center was asked for Ottawa's weather at FL387 and said it had no
// information. A centre controller reads the destination's observation.
func TestCenterReadsTheDestinationWeather(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"destination_weather"}}
	h := toOttawa(t, model, ottawaObservation(), true)
	heard, err := h.Pilot(context.Background(), "center, test one two three, request weather at Ottawa")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, answered.Text, "Ottawa weather at one one zero zero zulu, wind two five zero at one zero, "+
		"visibility one five miles, few two thousand five hundred, broken four thousand, temperature five, altimeter two niner niner two.")
	assert.NotContains(t, answered.Text, "overcast", "the sky is said up to the ceiling")
	assert.Contains(t, model.asked[contract.ModelTaskAnswer], `"key":"destination_weather"`)
	assert.Contains(t, model.asked[contract.ModelTaskAnswer], "A2992", "the model sees the report it is choosing")
}

// An observation older than one missed report is not read out, and the field's
// ATIS is where the pilot is sent instead.
func TestWithoutACurrentObservationThePilotIsSentToTheATIS(t *testing.T) {
	stale := ottawaObservation()
	stale.ObservedAt = time.Date(2026, 1, 1, 6, 0, 0, 0, time.UTC)
	model := &unplacedModel{intent: "off_procedure", unable: "the weather at Ottawa", explain: "destination_atis"}
	h := toOttawa(t, model, stale, true)
	heard, err := h.Pilot(context.Background(), "center, test one two three, request weather at Ottawa")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.NotContains(t, model.asked[contract.ModelTaskAnswer], "destination_weather")
	assert.Contains(t, model.asked[contract.ModelTaskExplain], `"key":"destination_atis"`)
	assert.Contains(t, answered.Text, "unable, I have no weather for Ottawa, the ATIS is on one two one")
}

// A destination publishing no ATIS is never offered as one.
func TestNoATISIsNeverOffered(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "the weather at Ottawa", explain: "destination_atis"}
	h := toOttawa(t, model, nil, false)
	heard, err := h.Pilot(context.Background(), "center, test one two three, request weather at Ottawa")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.NotContains(t, model.asked[contract.ModelTaskExplain], "destination_atis")
	assert.Contains(t, answered.Text, "no information on that")
}
