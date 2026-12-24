package runwayinuse

import (
	_ "embed"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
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
	// Source is where the preference is published.
	Source string `yaml:"source"`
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
		if contract.NormalizeRunway(preference.CalmWind) == "" {
			return nil, fmt.Errorf("runway preferences: %s names no calm wind runway", key)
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
	if !found {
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
