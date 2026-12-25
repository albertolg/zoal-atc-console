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

func switched(on bool) contract.Settings {
	return contract.SettingsFunc(func(_ context.Context, setting string, role contract.Role) (bool, error) {
		return on && setting == contract.SettingOpenLookups && role == contract.RoleCenter, nil
	})
}

// openCentre is Center with the displays the open tier reads and the given
// switch.
func openCentre(t *testing.T, model contract.LanguageModel, settings contract.Settings) *scenario.Harness {
	t.Helper()
	temperature, dewpoint := 7, -2
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(), Settings: settings,
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			airport, found := lookupAirports[icao]
			return airport, found, nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, icao string) (contract.Observation, bool, error) {
			return contract.Observation{Station: icao, ObservedAt: time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC),
				Wind: contract.Wind{DirectionDeg: 240, SpeedKts: 12, GustKts: 20}, VisibilityMeters: 24140,
				TemperatureC: &temperature, DewpointC: &dewpoint, AltimeterInHg: 29.88,
				AltimeterUnit: contract.PressureInHg}, icao == "CYUL", nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))
	return h
}

// unableLookingItUp is a question that matches nothing in the catalogue and
// that the explanation step says could be looked up.
func unableLookingItUp(lookup ...contract.ModelResponse) *unplacedModel {
	return &unplacedModel{intent: "off_procedure", unable: "the gusts at Montreal",
		explain: "look_it_up", lookup: lookup}
}

func toolCall(name string, args map[string]any) contract.ModelResponse {
	return contract.ModelResponse{Thinking: "look it up", ToolCalls: []contract.ModelToolCall{{Name: name, Arguments: args}}}
}

// With the switch off, the explanation step is never offered look_it_up and the
// open tier never runs.
func TestWithTheSwitchOffTheOpenTierIsNeverOffered(t *testing.T) {
	model := unableLookingItUp(toolCall("weather", map[string]any{"icao": "CYUL"}))
	h := openCentre(t, model, switched(false))
	heard, err := h.Pilot(context.Background(), "center, test one two three, how gusty is Montreal right now?")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.NotContains(t, model.asked[contract.ModelTaskExplain], "look_it_up")
	assert.Empty(t, model.asked[contract.ModelTaskLookup], "nothing went to the open tier")
	assert.Contains(t, answered.Text, "no information on that")

	none := unableLookingItUp()
	h = openCentre(t, none, nil)
	heard, err = h.Pilot(context.Background(), "center, test one two three, how gusty is Montreal right now?")
	require.NoError(t, err)
	scenario.AnswerNow(t, h, heard)
	assert.Equal(t, model.asked[contract.ModelTaskExplain], none.asked[contract.ModelTaskExplain],
		"switched off and never configured are the same prompt")
}

func TestWithTheSwitchOnCenterLooksItUpAndSaysTheCheckedSentence(t *testing.T) {
	model := unableLookingItUp(
		toolCall("weather", map[string]any{"icao": "CYUL"}),
		contract.ModelResponse{Text: `{"say":"Montreal at 1100Z, wind 240 at 12 knots gusting 20, altimeter 29.88","confidence":0.9}`},
	)
	h := openCentre(t, model, switched(true))
	heard, err := h.Pilot(context.Background(), "center, test one two three, how gusty is Montreal right now?")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, model.asked[contract.ModelTaskExplain], `"key":"look_it_up"`)
	assert.Contains(t, answered.Text, "Montreal at one one zero zero zulu, wind two four zero at one two knots gusting two zero, altimeter two niner eight eight")
	assert.Contains(t, model.asked[contract.ModelTaskLookup], "wind 240 at 12 knots gusting 20", "the model read the decoded report")

	state := centerState(t, h)
	assert.Nil(t, state.Asking, "answered and retired")
}

// A sentence that fails the check is not repaired: the pilot hears the same
// "unable" as without the open tier.
func TestASentenceThatFailsTheCheckIsTheUnableItAlwaysWas(t *testing.T) {
	model := unableLookingItUp(
		toolCall("weather", map[string]any{"icao": "CYUL"}),
		contract.ModelResponse{Text: `{"say":"Montreal gusting 35, expect a bumpy approach","confidence":0.9}`},
	)
	h := openCentre(t, model, switched(true))
	heard, err := h.Pilot(context.Background(), "center, test one two three, how gusty is Montreal right now?")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "35")
}

// The switch is read per role, so turning it on for Center affects Center
// alone.
func TestTheSwitchIsReadForCenter(t *testing.T) {
	var asked []contract.Role
	settings := contract.SettingsFunc(func(_ context.Context, _ string, role contract.Role) (bool, error) {
		asked = append(asked, role)
		return false, nil
	})
	h := openCentre(t, unableLookingItUp(), settings)
	heard, err := h.Pilot(context.Background(), "center, test one two three, how gusty is Montreal right now?")
	require.NoError(t, err)
	scenario.AnswerNow(t, h, heard)
	require.NotEmpty(t, asked)
	assert.Equal(t, contract.RoleCenter, asked[0])
}
