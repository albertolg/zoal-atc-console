package oceanic

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Shanwick is the UK's, New York the FAA's and Santa Maria ICAO's (NAT-O2).
func TestAnOceanicLevelIsSaidTheWayItsStateSaysIt(t *testing.T) {
	assert.Equal(t, "BAW1, climb and maintain flight level three six zero.",
		levelWords("BAW1", 36000, true, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, climb flight level three six zero.",
		levelWords("BAW1", 36000, true, contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, descend to flight level three four zero.",
		levelWords("BAW1", 34000, false, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "maintain flight level three six zero", assignWords("maintain", 36000, contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, contact Shanwick eight eight decimal seven niner.",
		contactWords("BAW1", "Shanwick", 88_790_000, contract.StandardUK).In(contract.LanguageEnglish))
}

// The same rule below the transition, where the level is feet and not a flight
// level: an oceanic position clears one near the coast, and the ICAO states say
// "feet" where Shanwick says "altitude".
func TestALowLevelIsSaidTheWayItsStateSaysIt(t *testing.T) {
	assert.Equal(t, "BAW1, climb and maintain one two thousand.",
		levelWords("BAW1", 12000, true, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, climb to altitude one two thousand feet.",
		levelWords("BAW1", 12000, true, contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, descend to one seven thousand five hundred feet.",
		levelWords("BAW1", 17500, false, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "maintain altitude one zero thousand five hundred feet",
		assignWords("maintain", 10500, contract.StandardUK).In(contract.LanguageEnglish))
}
