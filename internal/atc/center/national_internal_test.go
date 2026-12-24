package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A centre says its words under the state of the station it is, which routing
// carries from navdata (NAT-C1, NAT-C2).
func TestACentreSaysItsLevelsTheStatesWay(t *testing.T) {
	cases := []struct {
		standard contract.Standard
		feet     int
		climbing bool
		want     string
	}{
		{contract.StandardFAA, 35000, true, "DLH4, climb and maintain flight level three five zero."},
		{contract.StandardCanada, 11000, false, "DLH4, descend and maintain one one thousand."},
		{contract.StandardUnknown, 35000, true, "DLH4, climb and maintain flight level three five zero."},
		{contract.StandardICAO, 35000, true, "DLH4, climb to flight level three five zero."},
		{contract.StandardICAO, 11000, false, "DLH4, descend to one one thousand feet."},
		{contract.StandardUK, 35000, true, "DLH4, climb flight level three five zero."},
		{contract.StandardUK, 6000, false, "DLH4, descend to altitude six thousand feet."},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, altitudeWords("DLH4", c.feet, c.climbing, c.standard).In(contract.LanguageEnglish), c.standard)
	}
	assert.Equal(t, "DLH4, maintain flight level three five zero.", maintainWords("DLH4", 35000, contract.StandardICAO).In(contract.LanguageEnglish))
}

func TestACentreIdentifiesAndHandsOffTheStatesWay(t *testing.T) {
	assert.Equal(t, "DLH4, radar contact.", radarContactWords("DLH4", contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, identified.", radarContactWords("DLH4", contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, contact Langen Radar one two zero decimal eight.",
		contactWords("DLH4", "Langen Radar", 120_800_000, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, contact Toronto Center one three two point eight.",
		contactWords("DLH4", "Toronto Center", 132_800_000, contract.StandardCanada).In(contract.LanguageEnglish))
}

// A crossing restriction and the altimeter check have no FAA wording outside
// North America (NAT-C2, NAT-C3).
func TestACrossingAndTheAltimeterCheckAreTheStates(t *testing.T) {
	assert.Equal(t, "DLH4, cross PAITN at and maintain flight level two four zero.",
		crossingWords("DLH4", "PAITN", 24000, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, descend to reach flight level two four zero by ROLIS.",
		crossingWords("DLH4", "ROLIS", 24000, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, descend flight level two four zero, to be level by LOGAN.",
		crossingWords("DLH4", "LOGAN", 24000, contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, check altimeter setting and confirm level.",
		verifyAltimeterWords("DLH4", contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Contains(t, verifyAltimeterWords("DLH4", contract.StandardFAA).In(contract.LanguageEnglish), "two niner niner two")
}
