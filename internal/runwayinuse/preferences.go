package runwayinuse

import (
	_ "embed"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// preferencesYAML is the hand-kept correction to what a field's files say
// about which runway it prefers (preferences.yaml).
//
//go:embed preferences.yaml
var preferencesYAML []byte

// Preference is one field's entry.
type Preference struct {
	// CalmWind is the runway end used when the wind is below five knots and
	// the field authors no flow that applies.
	CalmWind string `yaml:"calm_wind"`
	// Uses is what the field really uses its runways for, where its flows are
	// too coarse to say.
	Uses RunwayUses `yaml:"uses"`
	// Winds is the crosswind the field really uses its flows up to, where they are
	// written as wind directions alone (wind_limits.go).
	Winds WindLimits `yaml:"winds"`
	// Source is where the preference is published.
	Source string `yaml:"source"`
}

// RunwayUses are the runway ends a field lands on and departs from, in every
// flow that uses them. An end it does not name keeps what its flows say.
type RunwayUses struct {
	Arrivals   []string `yaml:"arrivals"`
	Departures []string `yaml:"departures"`
}

// operations is what the uses say an end is for, nothing where they do not name
// it.
func (u *RunwayUses) operations(runway string) []string {
	var out []string
	for _, use := range []struct {
		operation string
		runways   []string
	}{{string(contract.RunwayArrival), u.Arrivals}, {string(contract.RunwayDeparture), u.Departures}} {
		for _, named := range use.runways {
			if sameEnd(named, runway) {
				out = append(out, use.operation)
				break
			}
		}
	}
	return out
}

// preferences is the table, read once. A table that does not read is a
// build that does not start: it is embedded, so the gate catches it first.
var preferences = mustPreferences(preferencesYAML)

// ParsePreferences reads the table, keyed by ICAO identifier.
func ParsePreferences(data []byte) (map[string]Preference, error) {
	var file struct {
		Airports map[string]Preference `yaml:"airports"`
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("runway preferences: %w", err)
	}
	out := make(map[string]Preference, len(file.Airports))
	for icao, preference := range file.Airports {
		key := strings.ToUpper(strings.TrimSpace(icao))
		uses := append(append([]string{}, preference.Uses.Arrivals...), preference.Uses.Departures...)
		if contract.NormalizeRunway(preference.CalmWind) == "" && len(uses) == 0 {
			return nil, fmt.Errorf("runway preferences: %s names no calm wind runway and no uses", key)
		}
		for _, runway := range uses {
			if contract.NormalizeRunway(runway) == "" {
				return nil, fmt.Errorf("runway preferences: %s uses %q, which is no runway", key, runway)
			}
		}
		if winds := preference.Winds; len(winds.Flows) > 0 && (winds.CrosswindKts <= 0 || winds.WetCrosswindKts <= 0) ||
			len(winds.Flows) == 0 && winds.CrosswindKts+winds.WetCrosswindKts != 0 {
			return nil, fmt.Errorf("runway preferences: %s gives a wind limit without its flows, dry or wet", key)
		}
		if strings.TrimSpace(preference.Source) == "" {
			return nil, fmt.Errorf("runway preferences: %s gives no source", key)
		}
		out[key] = preference
	}
	return out, nil
}

func mustPreferences(data []byte) map[string]Preference {
	preferences, err := ParsePreferences(data)
	if err != nil {
		panic(err)
	}
	return preferences
}

// calmWindPreferred is the table's calm wind runway for a field, ranked above
// anything its approaches could recommend.
func calmWindPreferred(icao string, preferred map[string]int) map[string]int {
	preference, found := preferences[strings.ToUpper(strings.TrimSpace(icao))]
	if !found || preference.CalmWind == "" {
		return preferred
	}
	if preferred == nil {
		preferred = map[string]int{}
	}
	preferred[contract.NormalizeRunway(preference.CalmWind)] += tablePreference
	return preferred
}

// tablePreference outranks any number of published approaches.
const tablePreference = 1_000_000

// withUses is the airport with its flows' runway uses corrected by the table: an
// end the table names is used for what it says, by every class, on the
// frequency the flow publishes for it. The airport given is not changed.
func withUses(airport *navdata.Airport, uses RunwayUses) *navdata.Airport {
	if len(uses.Arrivals) == 0 && len(uses.Departures) == 0 {
		return airport
	}
	corrected := *airport
	corrected.Flows = make([]navdata.Flow, len(airport.Flows))
	for i, flow := range airport.Flows {
		rules := make([]navdata.FlowRule, 0, len(flow.Runways))
		at := map[string]int{}
		for _, rule := range flow.Runways {
			if operations := uses.operations(rule.Runway); len(operations) > 0 {
				// One row for the end, however many the flow writes: an arrival
				// is spread across the rows.
				end := contract.NormalizeRunway(rule.Runway)
				if first, seen := at[end]; seen {
					if rules[first].FrequencyHz == 0 {
						rules[first].FrequencyHz = rule.FrequencyHz
					}
					continue
				}
				at[end] = len(rules)
				rule.Operations, rule.Classes = operations, nil
			}
			rules = append(rules, rule)
		}
		flow.Runways = rules
		corrected.Flows[i] = flow
	}
	return &corrected
}
