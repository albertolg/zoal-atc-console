package delivery

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A clearance's level and channel are said under the standard it was composed
// under (NAT-D1, NAT-F1), and so is the correction of its level.
func TestAClearanceIsSaidUnderItsOwnStandard(t *testing.T) {
	clearance := Clearance{
		Rules: RulesIFR, DestinationICAO: "EDDM", AltitudeFt: 5000,
		Squawk: "1234", DepartureFrequencyHz: 120_800_000, Standard: contract.StandardICAO,
	}
	text := clearanceWords("DLH4", clearance, false, nil).In(contract.LanguageEnglish)
	assert.Contains(t, text, "climb to five thousand feet")
	assert.Contains(t, text, "departure frequency one two zero decimal eight")
	assert.Equal(t, "climb to five thousand feet", correctionFor(clearance, elementAltitude).In(contract.LanguageEnglish))

	clearance.Standard = contract.StandardUK
	assert.Equal(t, "climb to altitude five thousand feet", correctionFor(clearance, elementAltitude).In(contract.LanguageEnglish))

	clearance.Standard = contract.StandardUnknown
	text = clearanceWords("DLH4", clearance, false, nil).In(contract.LanguageEnglish)
	assert.Contains(t, text, "climb and maintain five thousand")
	assert.Contains(t, text, "departure frequency one two zero point eight")
}
