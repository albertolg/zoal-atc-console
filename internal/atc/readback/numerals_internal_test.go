package readback

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNumeralsWritesTheDigitsAVoiceSays(t *testing.T) {
	for said, want := range map[string]string{
		"ACA21, climb and maintain flight level three eight zero.":       "ACA21, climb and maintain flight level 380.",
		"climb and maintain one two thousand, fly heading two four five": "climb and maintain 12000, fly heading 245",
		"descend and maintain one zero thousand five hundred.":           "descend and maintain 10500.",
		"contact Seoul Departure one two five point one five.":           "contact Seoul Departure 125.15.",
		"contact Langen Radar one two zero decimal eight.":               "contact Langen Radar 120.8.",
		"climb to five thousand feet":                                    "climb to 5000 feet",
		"runway zero seven, cleared for takeoff.":                        "runway 07, cleared for takeoff.",
		"squawk one six two one.":                                        "squawk 1621.",
		"descend and maintain four thousand.":                            "descend and maintain 4000.",
		"cleared to Chengdu Shuangliu Intl airport, BINI3C departure":    "cleared to Chengdu Shuangliu Intl airport, BINI3C departure",
		"expect flight level three eight zero, one zero minutes after":   "expect flight level 380, 10 minutes after",
		"traffic, two o'clock, niner miles, Boeing":                      "traffic, 2 o'clock, 9 miles, Boeing",
	} {
		assert.Equal(t, want, numerals(said), said)
	}
}

// Out of Incheon at FL380 the model answered expected "3800", heard "380". The
// controller never said 3800: that verdict compared something that was not
// this instruction.
func TestAnIncorrectAboutAValueTheControllerNeverSaidIsNotActedOn(t *testing.T) {
	instruction := numerals("ACA21, climb and maintain flight level three eight zero.")
	assert.True(t, misquoted(Verdict{Result: Incorrect, Element: "altitude", Expected: "3800", Heard: "380"}, instruction))
	assert.False(t, misquoted(Verdict{Result: Incorrect, Element: "altitude", Expected: "380", Heard: "370"}, instruction))
	assert.False(t, misquoted(Verdict{Result: Incorrect, Element: "altitude", Expected: "38000", Heard: "37000"}, instruction))
	assert.False(t, misquoted(Verdict{Result: Incorrect, Element: "altitude", Expected: "FL380", Heard: "FL370"}, instruction))
	assert.False(t, misquoted(Verdict{Result: Incorrect, Missing: true, Element: "altitude", Expected: "9999"}, instruction),
		"something left out is not a misquote")
	assert.False(t, misquoted(Verdict{Result: Incorrect, Element: "procedure", Expected: "BINI3C", Heard: "BINI3D"}, instruction),
		"a name is not a number")
}
