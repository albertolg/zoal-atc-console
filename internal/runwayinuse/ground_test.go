package runwayinuse

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The published section reads, and says what the FAA publishes: Denver's Ground
// positions by side, Atlanta's by runway, and Kennedy's second frequency as a
// spare.
func TestThePublishedTableReads(t *testing.T) {
	published, err := ParsePreferences(preferencesYAML)
	require.NoError(t, err)

	denver := published["KDEN"].Ground
	require.Len(t, denver, 2)
	sides := map[contract.FrequencyHz]string{}
	for i := range denver {
		sides[denver[i].Hz()] = denver[i].Side
	}
	assert.Equal(t, "east", sides[121_850_000])

	positions, _, found := Ground("katl")
	require.True(t, found)
	require.Len(t, positions, 3)
	assert.NotEmpty(t, positions[0].Runways)

	_, split, found := Ground("KJFK")
	require.True(t, found)
	assert.Equal(t, DividerNone, split.Divider)

	_, _, found = Ground("CYOW")
	assert.False(t, found, "a field in neither table")
}

// The FAA's calm wind runways come with it: Flagstaff's remark reads "RWY 21
// CALM WIND RWY." A field the hand-kept table names keeps its own.
func TestThePublishedTableGivesCalmWindRunways(t *testing.T) {
	published, err := ParsePreferences(preferencesYAML)
	require.NoError(t, err)
	assert.Equal(t, "21", published["KFLG"].CalmWind)
	assert.Greater(t, len(published), 250)

	ranked := calmWindPreferred("KFLG", map[string]int{"03": 5})
	assert.Greater(t, ranked["21"], ranked["03"])
	assert.Equal(t, "27", preferences["KSAN"].CalmWind, "typed by hand")
}

// A frequency is a channel to the kilohertz, however a float holds it.
func TestAGroundFrequencyIsItsChannel(t *testing.T) {
	for mhz, hz := range map[float64]contract.FrequencyHz{
		121.9: 121_900_000, 121.675: 121_675_000, 132.725: 132_725_000, 118.575: 118_575_000,
	} {
		position := GroundPosition{FrequencyMHz: mhz}
		assert.Equal(t, hz, position.Hz())
	}
}

func TestAGroundEntryRoutingCouldNotReadIsRefused(t *testing.T) {
	entry := func(body string) error {
		_, err := ParsePreferences([]byte("airports:\n  KDEN:\n" + body + "    source: x\n"))
		return err
	}
	assert.NoError(t, entry("    ground:\n      - frequency: 121.85\n        side: east\n"))
	assert.NoError(t, entry("    ground_split:\n      divider: perpendicular\n"))
	assert.Error(t, entry("    ground:\n      - frequency: 121.85\n        side: left\n"), "not a compass word")
	assert.Error(t, entry("    ground:\n      - frequency: 121.85\n"), "neither a side nor runways")
	assert.Error(t, entry("    ground:\n      - frequency: 121.85\n        side: east\n        runways: [\"17L/35R\"]\n"), "both")
	assert.Error(t, entry("    ground:\n      - frequency: 377.1\n        side: east\n"), "a UHF frequency no pilot here tunes")
	assert.Error(t, entry("    ground:\n      - frequency: 121.85\n        runways: [\"north\"]\n"), "no runway")
	assert.Error(t, entry("    ground_split:\n      divider: diagonal\n"))
	assert.Error(t, entry("    ground:\n      - frequency: 121.85\n        side: east\n    ground_split:\n      divider: none\n"), "areas and a divider")
}

// What is typed by hand wins over what is generated, key by key: a field's
// hand-kept runway uses do not hide its published Ground positions, and its
// hand-kept Ground positions replace the published ones.
func TestTheHandKeptTableWinsKeyByKey(t *testing.T) {
	published := map[string]Preference{
		"KDEN": {CalmWind: "17L", Ground: []GroundPosition{{FrequencyMHz: 121.85, Side: "east"}}, Source: "faa"},
		"KJFK": {GroundSplit: GroundSplit{Divider: DividerNone}, Source: "faa"},
	}
	kept := map[string]Preference{
		"KDEN": {Uses: RunwayUses{Departures: []string{"17L"}}, Source: "hand"},
		"KJFK": {Ground: []GroundPosition{{FrequencyMHz: 121.9, Side: "west"}}, Source: "hand"},
	}
	merged := overlay(kept, published)

	assert.Equal(t, "17L", merged["KDEN"].CalmWind)
	assert.Equal(t, []string{"17L"}, merged["KDEN"].Uses.Departures)
	assert.Len(t, merged["KDEN"].Ground, 1, "the published positions stay")
	assert.Equal(t, "hand", merged["KDEN"].Source)
	assert.Equal(t, "west", merged["KJFK"].Ground[0].Side)
	assert.Empty(t, merged["KJFK"].GroundSplit.Divider, "the hand-kept positions replace the published divider")
}
