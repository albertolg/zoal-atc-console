package runwayinuse

import (
	_ "embed"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// preferencesYAML is the correction to what a field's files say
// (preferences.yaml): its airports section typed by hand, and under it a
// published section that scripts/fetch-faa-preferences.sh writes from the FAA's
// files and nobody edits.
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
	// Ground is the part of the field each Ground position works, where the
	// field publishes several (ground.go).
	Ground []GroundPosition `yaml:"ground"`
	// GroundSplit is how the field is divided between its Ground positions
	// where nothing published says.
	GroundSplit GroundSplit `yaml:"ground_split"`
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

// ParsePreferences reads the table, keyed by ICAO identifier: what is typed by
// hand, and under each key it leaves empty, what is published.
func ParsePreferences(data []byte) (map[string]Preference, error) {
	var file struct {
		Airports  map[string]Preference `yaml:"airports"`
		Published map[string]Preference `yaml:"published"`
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("runway preferences: %w", err)
	}
	kept, err := checked(file.Airports)
	if err != nil {
		return nil, err
	}
	published, err := checked(file.Published)
	if err != nil {
		return nil, err
	}
	return overlay(kept, published), nil
}

// checked is one section of the table with its identifiers made uniform, or
// the first entry in it that cannot be used.
func checked(section map[string]Preference) (map[string]Preference, error) {
	out := make(map[string]Preference, len(section))
	for icao, preference := range section {
		key := strings.ToUpper(strings.TrimSpace(icao))
		uses := append(append([]string{}, preference.Uses.Arrivals...), preference.Uses.Departures...)
		if contract.NormalizeRunway(preference.CalmWind) == "" && len(uses) == 0 &&
			len(preference.Ground) == 0 && preference.GroundSplit.Divider == "" {
			return nil, fmt.Errorf("runway preferences: %s names no calm wind runway, no uses and no ground positions", key)
		}
		if err := preference.checkGround(key); err != nil {
			return nil, err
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

// overlay is the hand-kept table with what the published one adds: a field the
// hand-kept table does not have, and each key it leaves empty for one it does.
func overlay(kept, published map[string]Preference) map[string]Preference {
	out := make(map[string]Preference, len(kept)+len(published))
	for icao, preference := range published {
		out[icao] = preference
	}
	for icao, preference := range kept {
		under, found := published[icao]
		if !found {
			out[icao] = preference
			continue
		}
		if preference.CalmWind == "" {
			preference.CalmWind = under.CalmWind
		}
		if len(preference.Ground) == 0 && preference.GroundSplit.Divider == "" {
			preference.Ground, preference.GroundSplit = under.Ground, under.GroundSplit
		}
		out[icao] = preference
	}
	return out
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
