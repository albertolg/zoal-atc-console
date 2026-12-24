package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Above the field's transition altitude an approach descent is a flight level,
// which this position used to say in feet whatever the level (NAT-A3): at
// Frankfurt's 5,000 feet, FL120 was "one two thousand".
func TestAnApproachSaysAFlightLevelAboveTheTransitionAltitude(t *testing.T) {
	frankfurt := contract.Airport{Country: "DEU Germany", TransitionAltitudeFt: 5000}
	assert.Equal(t, "descend to flight level one two zero", assignWords(verbDescend, 12000, frankfurt).In(contract.LanguageEnglish))
	assert.Equal(t, "descend to four thousand feet", assignWords(verbDescend, 4000, frankfurt).In(contract.LanguageEnglish))

	chicago := contract.Airport{Country: "USA United States", TransitionAltitudeFt: 18000}
	assert.Equal(t, "descend and maintain one two thousand", assignWords(verbDescend, 12000, chicago).In(contract.LanguageEnglish))

	heathrow := contract.Airport{Country: "GBR United Kingdom", TransitionAltitudeFt: 6000}
	assert.Equal(t, "descend flight level zero seven zero", assignWords(verbDescend, 7000, heathrow).In(contract.LanguageEnglish))
	assert.Equal(t, "descend to altitude four thousand feet", assignWords(verbDescend, 4000, heathrow).In(contract.LanguageEnglish))
	assert.Equal(t, "climb to altitude three thousand feet", assignWords(verbClimb, 3000, heathrow).In(contract.LanguageEnglish))
}

// The approach clearance's altitude restriction is said the same way.
func TestTheInterceptIsSaidTheWayTheStateSaysIt(t *testing.T) {
	ils := contract.Procedure{Approach: contract.ApproachILS, Ident: "I25L"}
	frankfurt := contract.Airport{Country: "DEU Germany", TransitionAltitudeFt: 5000}
	assert.Contains(t,
		interceptWords("DLH4", "turn left", 220, 4000, 0, ils, "25L", frankfurt).In(contract.LanguageEnglish),
		"maintain four thousand feet until established on the localizer")
}

// Visibility is statute miles in North America and metres or kilometres
// elsewhere, as the field's own report gives it (NAT-A4).
func TestVisibilityIsSaidInTheStatesUnit(t *testing.T) {
	assert.Equal(t, "less than one mile", spokenVisibility(800, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "eight hundred metres", spokenVisibility(800, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "one thousand five hundred metres", spokenVisibility(1500, contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "eight kilometres", spokenVisibility(8000, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "one zero kilometres", spokenVisibility(9999, contract.StandardICAO).In(contract.LanguageEnglish))
}

// Approach's wind, as Tower says it (NAT-T1).
func TestApproachSaysTheWindTheStatesWay(t *testing.T) {
	wind := contract.Wind{DirectionDeg: 70, SpeedKts: 8}
	assert.Equal(t, "wind zero seven zero at eight", windWords(wind, contract.StandardCanada).In(contract.LanguageEnglish))
	assert.Equal(t, "wind zero seven zero degrees eight knots", windWords(wind, contract.StandardICAO).In(contract.LanguageEnglish))
}

// Every kind of wind report, in the words Approach had for it before the walk
// over a wind was shared.
func TestApproachSaysEveryKindOfWind(t *testing.T) {
	gusting := contract.Wind{DirectionDeg: 270, SpeedKts: 15, GustKts: 25}
	variable := contract.Wind{Variable: true, SpeedKts: 3}
	for _, test := range []struct {
		wind contract.Wind
		faa  string
		icao string
	}{
		{contract.Wind{Calm: true}, "wind calm", "wind calm"},
		{variable, "wind variable at three", "wind variable three knots"},
		{gusting, "wind two seven zero at one five gusting two five",
			"wind two seven zero degrees one five knots gusting two five knots"},
		{contract.Wind{Variable: true}, "", ""},
		{contract.Wind{DirectionDeg: 270}, "", ""},
	} {
		assert.Equal(t, test.faa, windWords(test.wind, contract.StandardFAA).In(contract.LanguageEnglish))
		assert.Equal(t, test.icao, windWords(test.wind, contract.StandardICAO).In(contract.LanguageEnglish))
	}
}

func TestAVisibilityUnderAHundredMetresHasNoNumber(t *testing.T) {
	assert.Empty(t, spokenMetres(50).In(contract.LanguageEnglish))
	assert.Equal(t, "one hundred", spokenMetres(100).In(contract.LanguageEnglish))
}
