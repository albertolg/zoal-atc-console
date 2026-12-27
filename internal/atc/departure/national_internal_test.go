package departure

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level is assigned the way the field's state says it: "and maintain" in
// North America, "to" with the unit under ICAO, and the UK's "to" dropped
// before a flight level.
func TestALevelIsAssignedTheWayTheStateSaysIt(t *testing.T) {
	field := func(country string) contract.Airport {
		return contract.Airport{Country: country, TransitionAltitudeFt: 5000}
	}
	cases := []struct {
		country string
		verb    levelVerb
		feet    int
		want    string
	}{
		{"USA United States", verbClimb, 4000, "climb and maintain four thousand"},
		{"CAN Canada", verbClimb, 12000, "climb and maintain flight level one two zero"},
		{"", verbDescend, 3000, "descend and maintain three thousand"},
		{"DEU Germany", verbClimb, 12000, "climb to flight level one two zero"},
		{"DEU Germany", verbDescend, 4000, "descend to four thousand feet"},
		{"DEU Germany", verbMaintain, 4000, "maintain four thousand feet"},
		{"GBR United Kingdom", verbClimb, 8000, "climb flight level zero eight zero"},
		{"GBR United Kingdom", verbDescend, 3000, "descend to altitude three thousand feet"},
		{"GBR United Kingdom", verbMaintain, 3000, "maintain altitude three thousand feet"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, assignWords(c.verb, c.feet, field(c.country)).In(contract.LanguageEnglish), c.country)
	}
}

// Identification is "radar contact" to the FAA and "identified" under ICAO.
func TestIdentificationIsSaidTheWayTheStateSaysIt(t *testing.T) {
	where := relative{DistanceNM: 5, Bearing: "east"}
	assert.Equal(t, "DLH4, radar contact, five miles east of Frankfurt.",
		radarContactWords("DLH4", where, "Frankfurt", contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, identified, five miles east of Frankfurt.",
		radarContactWords("DLH4", where, "Frankfurt", contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, not identified, say position.", sayPositionWords("DLH4", contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "DLH4, contact Langen Radar one two zero decimal eight.",
		contactWords("DLH4", "Langen Radar", 120_800_000, contract.StandardICAO).In(contract.LanguageEnglish))
}

// With the position left out, the identification stands alone in every language.
func TestRadarContactStandsAloneInEveryLanguage(t *testing.T) {
	for language, want := range map[contract.Language][2]string{
		contract.LanguageEnglish: {"DLH4, radar contact.", "DLH4, identified."},
		contract.LanguageFrench:  {"DLH4, contact radar.", "DLH4, identifié."},
		contract.LanguageSpanish: {"DLH4, contacto radar.", "DLH4, identificado."},
		contract.LanguageItalian: {"DLH4, contatto radar.", "DLH4, identificati."},
	} {
		assert.Equal(t, want[0], radarContactWords("DLH4", relative{}, "", contract.StandardFAA).In(language))
		assert.Equal(t, want[1], radarContactWords("DLH4", relative{}, "", contract.StandardUK).In(language))
	}
}

// A short navaid is spelled and a waypoint is a word. Departure writes "X-ray"
// with its hyphen.
func TestAShortFixIsSpelledAndALongOneIsAWord(t *testing.T) {
	assert.Equal(t, "Alpha X-ray Yankee", spokenFix("axy"))
	assert.Equal(t, "Yankee 2", spokenFix("Y2"))
	assert.Equal(t, "TUKIR", spokenFix("TUKIR"))
}
