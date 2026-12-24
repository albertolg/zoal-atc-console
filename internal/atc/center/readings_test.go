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

func cockpitShowing(selected, baro, heading float64, mode int) *contract.Cockpit {
	return &contract.Cockpit{SelectedAltitudeFt: &selected, BaroSettingInHg: &baro,
		SelectedHeadingDeg: &heading, TransponderMode: &mode}
}

func reading(t *testing.T, cockpit *contract.Cockpit, named ...string) (*unplacedModel, *contract.Transmission) {
	t.Helper()
	model := &unplacedModel{intent: "off_procedure", facts: named}
	h, err := scenario.New(center.New(center.Dependencies{Model: model, Airspace: airspace()}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	world := flying(-74, 23000, 90)
	world.Ownship.Cockpit = cockpit
	world.Ownship.SquawkCode = 4021
	world.Ownship.IndicatedAirspeedKts = 262.4
	h.Tune(centreChannel).World(world)
	heard, err := h.Pilot(context.Background(), "center, test one two three, what do you see?")
	require.NoError(t, err)
	return model, scenario.AnswerNow(t, h, heard)
}

// "What altitude do you see selected in our window?" is the Mode S downlink a
// centre's display shows, read as the aircraft reported it.
func TestCenterReadsWhatTheInstrumentsAreSetTo(t *testing.T) {
	cases := map[string]string{
		"aircraft_reading:selected_altitude":  "I show flight level three niner zero selected",
		"aircraft_reading:baro_setting":       "I show your altimeter set to two niner niner two",
		"aircraft_reading:selected_heading":   "I show heading one zero one selected",
		"aircraft_reading:transponder_mode":   "I show your transponder on, with altitude",
		"aircraft_reading:transponder_code":   "I show you squawking four zero two one",
		"aircraft_reading:indicated_airspeed": "I show you at two six two knots indicated",
	}
	for named, said := range cases {
		model, answered := reading(t, cockpitShowing(38_990, 29.92, 101.4, 3), named)
		assert.Contains(t, answered.Text, said, named)
		assert.Contains(t, model.asked[contract.ModelTaskAnswer], `"key":"aircraft_reading"`)
	}
}

// An aircraft whose client reports no cockpit is never offered one: a
// selected altitude of zero and none are different claims.
func TestAReadingTheAircraftDidNotReportIsNotOffered(t *testing.T) {
	model, answered := reading(t, nil, "aircraft_reading:selected_altitude")
	assert.NotContains(t, answered.Text, "selected")
	prompt := model.asked[contract.ModelTaskAnswer]
	assert.NotContains(t, prompt, "selected_altitude", "no cockpit, no selected altitude to offer")
	assert.Contains(t, prompt, "transponder_code", "the squawk is still on the display")
}
