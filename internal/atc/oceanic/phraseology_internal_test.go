package oceanic

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level is a flight level from eighteen thousand, and feet below it.
func TestALevelIsSaidAsItIsFlown(t *testing.T) {
	for _, one := range []struct {
		feet int
		said string
	}{
		{35000, "flight level three five zero"},
		{18000, "flight level one eight zero"},
		{17900, "one seven thousand niner hundred"},
		{12000, "one two thousand"},
		{1500, "one thousand five hundred"},
		{500, "five hundred"},
	} {
		assert.Equal(t, one.said, spokenLevel(one.feet).In(contract.LanguageEnglish), "%d feet", one.feet)
	}
}

// The level to verify is the aircraft's altitude rounded to the hundred, so
// 34,960 feet is said as flight level three five zero.
func TestAVerifiedLevelIsRoundedToWhatAPilotWouldSay(t *testing.T) {
	assert.Equal(t, 35000, roundLevel(34960))
	assert.Equal(t, 34900, roundLevel(34949))
	assert.Equal(t, "TEST123, verify level, showing flight level three five zero.",
		verifyLevelWords("TEST123", 34960).In(contract.LanguageEnglish))
}

// A position with no published name is called by its role. Oceanic hands an
// aircraft on to three kinds of position and has a word for each.
func TestAPositionIsCalledByTheWorkItDoes(t *testing.T) {
	for _, one := range []struct {
		role contract.Role
		want string
	}{
		{contract.RoleOceanic, "Oceanic"},
		{contract.RoleCenter, "Center"},
		{contract.RoleApproach, "Approach"},
		{contract.RoleTower, ""},
	} {
		assert.Equal(t, one.want, spokenPosition(contract.StationView{Role: one.role}), "%s", one.role)
	}
	assert.Equal(t, "Gander Oceanic",
		spokenPosition(contract.StationView{Name: "Gander Oceanic", Role: contract.RoleOceanic}),
		"a published name is what is said, not the role appended to it")
}

// "Unable" names the position the level is expected from, when there is one.
func TestUnableNamesThePositionTheLevelIsExpectedFrom(t *testing.T) {
	assert.Equal(t, "TEST123, unable, expect it from Shanwick.",
		unableLevelWords("TEST123", "Shanwick").In(contract.LanguageEnglish))
	assert.Equal(t, "TEST123, unable.", unableLevelWords("TEST123", "").In(contract.LanguageEnglish))
}

// A position with no published channel is named without a frequency.
func TestAContactWithNoChannelNamesOnlyThePosition(t *testing.T) {
	assert.Equal(t, "TEST123, contact Shanwick.",
		contactWords("TEST123", "Shanwick", 0, contract.StandardUK).In(contract.LanguageEnglish))
}

// A level request with no level in it is asked for the level, never answered
// with one this position chose.
func TestAPilotIsAskedForTheLevelTheyWant(t *testing.T) {
	assert.Equal(t, "TEST123, say requested level.",
		sayLevelWords("TEST123").In(contract.LanguageEnglish))
}
