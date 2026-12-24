package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A clock position is said as the hour, never digit by digit: "twelve
// o'clock", not "one two o'clock" (FAA JO 7110.65 2-1-21), and in each
// language the way an hour is said there.
func TestAClockPositionIsSaidAsTheHour(t *testing.T) {
	traffic := func(clock int) contract.Words {
		return line("traffic", "clock", clockWords(clock), "distance", line("miles", "distance", spokenDistance(4)))
	}
	assert.Equal(t, "traffic, twelve o'clock, four miles", traffic(12).In(contract.LanguageEnglish))
	assert.Equal(t, "traffic, eleven o'clock, four miles", traffic(11).In(contract.LanguageEnglish))
	assert.Contains(t, traffic(12).In(contract.LanguageSpanish), "a las doce")
	assert.Contains(t, traffic(1).In(contract.LanguageSpanish), "a la una")
	assert.Contains(t, traffic(12).In(contract.LanguageFrench), "à douze heures")
	assert.Contains(t, traffic(1).In(contract.LanguageFrench), "à une heure")
}
