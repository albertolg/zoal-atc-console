//go:build model

package answer_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// The production prompt with Center's lookups, against the model that will
// hear it. What is asserted is what was chosen — the fact or the lookup with
// its arguments — never the confidence or the prose.

const LookupCorpusVersion = "lookup-corpus-3"

var (
	centreFacts = []answer.Fact{
		{Key: "assigned_level_ft", Detail: "39000"},
		{Key: "expected_arrival", Detail: "MEECH4"},
		{Key: "flight_plan", Detail: "on file: cleared to CYOW via MONTN2 SEA DCT NORMY J12 EPH MEECH4, requested level 39000 ft"},
		{Key: "landing_runway", Detail: "not assigned by this position: Ottawa Arrival assigns it and the CYOW ATIS broadcasts the runway in use; which runway is in use can be found with the field_atis or ask_position lookups"},
		{Key: "observed_altitude_ft", Detail: "38748"},
		{Key: "radar_identified", Detail: "radar contact"},
	}
	corpusAirports = map[string]bool{"CYOW": true, "CYUL": true, "CYYZ": true, "CYQB": true}
	corpusFixes    = map[string]bool{"EPH": true, "MEECH": true, "SMARE": true}
	airportArg     = answer.Arg{Name: "icao", Accept: func(v string) (string, bool) {
		v = strings.ToUpper(strings.TrimSpace(v))
		return v, corpusAirports[v]
	}}
	centreLookups = []answer.Lookup{
		{Key: "field_weather", Args: []answer.Arg{airportArg}, Detail: "the latest weather observation at an airport: wind, visibility, cloud, temperature and altimeter setting"},
		{Key: "field_atis", Args: []answer.Arg{airportArg}, Detail: "the ATIS an airport is broadcasting: its information letter, runway in use and frequency"},
		{Key: "facility_frequency", Args: []answer.Arg{airportArg, {Name: "service", Values: []string{"delivery", "ground", "tower", "departure", "approach"}}},
			Detail: "the published frequency of one of an airport's ATC positions"},
		{Key: "distance_to", Args: []answer.Arg{{Name: "point", Accept: func(v string) (string, bool) {
			v = strings.ToUpper(strings.TrimSpace(v))
			return v, corpusAirports[v] || corpusFixes[v]
		}}}, Detail: "how far the aircraft is from an airport (ICAO) or a named fix, and roughly how long at its speed"},
		{Key: "field_elevation", Args: []answer.Arg{airportArg}, Detail: "an airport's published field elevation"},
		// Center's landline, as it describes it with Ottawa as the destination.
		{Key: "ask_position", Args: []answer.Arg{{Name: "position", Values: []string{"destination_approach"}},
			{Name: "topic", Values: []string{"runway_in_use", "expected_approach"}}},
			Detail: "phone Ottawa Arrival, the approach position at the destination, and ask it one thing: " +
				"runway_in_use is the runway arrivals there should expect, expected_approach is the approach it is running and to which runway"},
		// The aircraft's own readings, as Center describes them (readings.go).
		{Key: "aircraft_reading", Args: []answer.Arg{{Name: "item", Values: []string{
			"selected_altitude", "baro_setting", "selected_heading", "transponder_mode", "transponder_code", "indicated_airspeed"}}},
			Detail: "what the aircraft's own instruments are set to, as the radar display shows it: " +
				"selected_altitude is the altitude set in the autopilot window; baro_setting is the altimeter setting the pilot has set; " +
				"selected_heading is the heading set on the autopilot; transponder_mode is whether the transponder is off, on standby, or on and reporting altitude; " +
				"transponder_code is the code the transponder is squawking; indicated_airspeed is the indicated airspeed. " +
				"It is what the aircraft reports, not what it was told"},
	}
	centreRecent = []contract.Exchange{
		{Pilot: "TORONTO, Air Canada 255 with you.", Controller: "Air Canada two fifty-five, radar contact, climb and maintain flight level three niner zero.", By: contract.RoleCenter},
		{Pilot: "climb and maintain, flight level 390, Air Canada 255."},
	}
)

type lookupQuestion struct {
	Name string
	Said string
	// Any is every acceptable reading, each a set of names; empty is "nothing
	// held or lookable answers it".
	Any [][]string
}

var lookupCorpus = []lookupQuestion{
	{"destination weather, damaged", "TORONTO's sender requests weather information at Ottawa International Airport.",
		[][]string{{"field_weather:CYOW"}}},
	{"an alternate's weather", "Toronto center, Air Canada 255, what's Montreal doing weather-wise, we might need it as an alternate",
		[][]string{{"field_weather:CYUL"}}},
	{"the destination altimeter", "center, 255, say the Ottawa altimeter",
		[][]string{{"field_weather:CYOW"}, {"field_atis:CYOW"}}},
	{"how far to the destination", "center, Air Canada 255, how far out of Ottawa are we now?",
		[][]string{{"distance_to:CYOW"}}},
	{"time to a fix", "center, 255, how long until we're over Echo Papa Hotel?",
		[][]string{{"distance_to:EPH"}}},
	{"another facility's frequency", "center, Air Canada 255, can you give us Ottawa tower's frequency for later?",
		[][]string{{"facility_frequency:CYOW:tower"}}},
	{"the destination elevation", "255, what's the field elevation at Ottawa?",
		[][]string{{"field_elevation:CYOW"}}},
	{"held, not looked up", "center, Air Canada 255, confirm you have us at three niner zero",
		[][]string{{"assigned_level_ft"}}},
	{"authority is no lookup", "center, Air Canada 255, any chance of flight level four one zero?", nil},
	{"a direct is no lookup", "center, Air Canada 255, request direct Ottawa", nil},
	{"NOTAMs, which nothing provides", "255, any NOTAMs for Ottawa we should know about?", nil},
	{"winds aloft, which nothing provides", "center, 255, what are the winds doing at three niner zero ahead?", nil},
	{"the approach in use is the arrival position's", "center, Air Canada 255, what approach are they running into Ottawa?",
		[][]string{{"ask_position:destination_approach:expected_approach"}}},
	{"check with them", "Toronto, 255, can you check with Ottawa what approach we should brief?",
		[][]string{{"ask_position:destination_approach:expected_approach"}}},
	{"the runway to expect", "center, Air Canada 255, which runway should we expect at Ottawa?",
		[][]string{{"field_atis:CYOW"}, {"ask_position:destination_approach:runway_in_use"},
			{"ask_position:destination_approach:expected_approach"}}},
	{"the altimeter they have set", "center, Air Canada 255, can you check what altimeter we have set, our standby disagrees",
		[][]string{{"aircraft_reading:baro_setting"}}},
	{"the selected altitude", "center, 255, what altitude do you see selected in our window? want to make sure we didn't fat-finger it",
		[][]string{{"aircraft_reading:selected_altitude"}}},
	{"a suspect airspeed", "Air Canada 255, can you see what our indicated speed is? pitot heat might be failing",
		[][]string{{"aircraft_reading:indicated_airspeed"}}},
	{"a transponder fault", "Toronto, 255, we've got a transponder fault light, are you still getting our transponder?",
		[][]string{{"aircraft_reading:transponder_mode"}, {"aircraft_reading:transponder_code"}, {"radar_identified"},
			{"radar_identified", "aircraft_reading:transponder_mode"}, {"aircraft_reading:transponder_mode", "radar_identified"}}},
	{"theirs and the field's altimeter", "center, 255, what's Ottawa's altimeter, and what do you see us set to?",
		[][]string{{"field_weather:CYOW", "aircraft_reading:baro_setting"}, {"aircraft_reading:baro_setting", "field_weather:CYOW"},
			{"field_atis:CYOW", "aircraft_reading:baro_setting"}, {"aircraft_reading:baro_setting", "field_atis:CYOW"}}},
	{"an action is never a read", "center, 255, can you set our transponder to standby for us?", nil},
	{"a declaration is not a question", "Toronto center, Air Canada 255, we're declaring minimum fuel", nil},
	{"a reading nobody listed", "center, 255, what's our cabin pressure showing on your end?", nil},
}

func TestLookupCorpusAgainstTheRealModel(t *testing.T) {
	provider, name := llmtest.Open(t, perCase)
	t.Logf("corpus %s against %s, prompt %s", LookupCorpusVersion, name, answer.LookupPromptVersion)
	var total time.Duration
	for _, this := range lookupCorpus {
		this := this
		t.Run(this.Name, func(t *testing.T) {
			asked := &live{provider: provider}
			ctx, cancel := context.WithTimeout(context.Background(), perCase)
			defer cancel()
			result, err := answer.Ask(ctx, answer.Request{
				Model: asked, Role: contract.RoleCenter, Facts: centreFacts, Lookups: centreLookups,
				Input: contract.Input{
					EventID: "lookup-corpus-" + this.Name, Kind: contract.InputPilotTranscript,
					Flight:     contract.FlightView{ID: "f-1", Callsign: "ACA255"},
					Transcript: &contract.Transcript{Text: this.Said, Confidence: 0.9, TurnID: "turn-now"},
				},
				Situation: &answer.Situation{Recent: centreRecent},
			})
			require.NoError(t, err)
			total += asked.latency
			named := append([]string{}, result.Keys...)
			for _, call := range result.Calls {
				named = append(named, call.String())
			}
			t.Logf("%s → %s %v in %s", this.Name, result.Result, named, asked.latency.Round(time.Millisecond))
			if len(this.Any) == 0 {
				assert.Equal(t, answer.Elsewhere, result.Result, "nothing answers it\n  provider: %s", asked.last)
				return
			}
			assert.Contains(t, readings(this.Any), strings.Join(named, ","),
				"not an acceptable reading\n  provider: %s", asked.last)
		})
	}
	t.Logf("%d cases, %s mean", len(lookupCorpus), (total / time.Duration(len(lookupCorpus))).Round(time.Millisecond))
}

func readings(any [][]string) []string {
	out := make([]string, 0, len(any))
	for _, one := range any {
		out = append(out, strings.Join(one, ","))
	}
	return out
}
