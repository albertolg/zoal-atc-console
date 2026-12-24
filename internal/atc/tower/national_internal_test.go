package tower

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// North America says "at"; ICAO and the UK say the units (NAT-T1).
func TestTheWindIsSaidTheWayTheStateSaysIt(t *testing.T) {
	gusting := contract.Wind{DirectionDeg: 270, SpeedKts: 15, GustKts: 25}
	assert.Equal(t, "wind two seven zero at one five gusting two five", windWords(gusting, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "wind two seven zero at one five gusting two five", windWords(gusting, contract.StandardCanada).In(contract.LanguageEnglish))
	assert.Equal(t, "wind two seven zero at one five gusting two five", windWords(gusting, contract.StandardUnknown).In(contract.LanguageEnglish))
	assert.Equal(t, "wind two seven zero degrees one five knots gusting two five knots",
		windWords(gusting, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "wind two seven zero degrees one five knots gusting two five knots",
		windWords(gusting, contract.StandardUK).In(contract.LanguageEnglish))

	variable := contract.Wind{Variable: true, SpeedKts: 3}
	assert.Equal(t, "wind variable at three", windWords(variable, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "wind variable three knots", windWords(variable, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "wind calm", windWords(contract.Wind{Calm: true}, contract.StandardICAO).In(contract.LanguageEnglish))
}

// The option is an FAA clearance; elsewhere a pilot asking for it is cleared
// for the touch and go (NAT-T2).
func TestTheOptionIsOnlyClearedWhereItExists(t *testing.T) {
	assert.Equal(t, ClearanceOption, arrivalKind("option", contract.StandardFAA))
	assert.Equal(t, ClearanceOption, arrivalKind("option", contract.StandardUnknown))
	assert.Equal(t, ClearanceTouchAndGo, arrivalKind("option", contract.StandardICAO))
	assert.Equal(t, ClearanceTouchAndGo, arrivalKind("option", contract.StandardUK))
	assert.Equal(t, ClearanceLanding, arrivalKind("", contract.StandardICAO))
}

// A handoff names the channel with "decimal" under ICAO (NAT-T4).
func TestAHandoffSaysTheChannelTheStatesWay(t *testing.T) {
	channel := contract.FrequencyHz(120_800_000)
	assert.Equal(t, "DLH4, contact Departure one two zero point eight.",
		handOnWords("DLH4", literal("Departure"), channel, 0, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, contact Departure one two zero decimal eight.",
		handOnWords("DLH4", literal("Departure"), channel, 0, contract.StandardICAO).In(contract.LanguageEnglish))
}
