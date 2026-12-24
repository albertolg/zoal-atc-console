package runwayinuse

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The table that ships reads, and every entry names a runway and a source.
func TestThePreferencesTableReads(t *testing.T) {
	preferences, err := ParsePreferences(preferencesYAML)
	require.NoError(t, err)
	assert.Equal(t, "27", preferences["KSAN"].CalmWind)
}

// A field the table names takes its calm wind runway over the end its
// approaches recommend: San Diego's only ILS is to 09, and 27 is its runway.
func TestTheTableOutranksTheApproaches(t *testing.T) {
	ranked := calmWindPreferred("ksan", map[string]int{"09": 1001, "27": 3})
	assert.Greater(t, ranked["27"], ranked["09"])
	assert.Equal(t, map[string]int{"09": 1}, calmWindPreferred("CYOW", map[string]int{"09": 1}), "a field not in it is left alone")
}

func TestAnEntryWithoutARunwayOrASourceIsRefused(t *testing.T) {
	_, err := ParsePreferences([]byte("airports:\n  KSAN:\n    source: x\n"))
	assert.Error(t, err)
	_, err = ParsePreferences([]byte("airports:\n  KSAN:\n    calm_wind: \"27\"\n"))
	assert.Error(t, err)
	_, err = ParsePreferences([]byte("airports:\n  KSAN:\n    calm_wind: \"27\"\n    source: x\n    noise: y\n"))
	assert.Error(t, err, "a field nothing reads is a typo, not an extension")
}
