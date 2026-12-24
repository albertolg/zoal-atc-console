package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestFrequenciesSaidInTheFormsTranscriptsCarry(t *testing.T) {
	for text, want := range map[string]contract.FrequencyHz{
		"118.35 AC21.":               118350000,
		"Contact ground 119.1 AC21.": 119100000,
		"128.8 AC21.":                128800000,
		"Contact round 121.9 when ready to taxi AC21.": 121900000,
		"one one eight point three five, AC21":         118350000,
		"one two one decimal niner":                    121900000,
		"124,02 AC21":                                  124020000,
	} {
		assert.Equal(t, []contract.FrequencyHz{want}, contract.FrequenciesSaid(text), text)
	}
}

// Things a pilot says that carry numbers and are not frequencies.
func TestNumbersThatAreNotFrequenciesAreNotRead(t *testing.T) {
	for _, text := range []string{
		"Toronto Centre AC21, flight level 12000.",
		"squawk 0013",
		"heading 250",
		"runway 05 AC21",
		"descend to flight level 250 via 295",
		"altimeter 30.52",
	} {
		assert.Empty(t, contract.FrequenciesSaid(text), text)
	}
}

func TestNamesAnotherFrequency(t *testing.T) {
	assert.True(t, contract.NamesAnotherFrequency("118.35 AC21", 121900000))
	assert.False(t, contract.NamesAnotherFrequency("121.9 AC21", 121900000), "its own channel")
	assert.False(t, contract.NamesAnotherFrequency("ready to taxi", 121900000), "no channel at all")
}
