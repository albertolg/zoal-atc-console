package oceanic

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level is said as it is flown: a flight level from eighteen thousand, and
// feet below it. Oceanic traffic is above the transition everywhere it flies,
// so the feet are the rare case — and the one where a misheard digit puts an
// aircraft somewhere it was not cleared to be.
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

// What is verified is the level the aircraft is at, said as a level is said and
// rounded to the hundred a pilot would have read out: 34,960 feet is the level
// three five zero, and asking about the difference between them is asking
// whether the pilot can count.
func TestAVerifiedLevelIsRoundedToWhatAPilotWouldSay(t *testing.T) {
	assert.Equal(t, 35000, roundLevel(34960))
	assert.Equal(t, 34900, roundLevel(34949))
	assert.Equal(t, "TEST123, verify level, showing flight level three five zero.",
		verifyLevelWords("TEST123", 34960).In(contract.LanguageEnglish))
}

// A position with no published name is called by the work it does. Oceanic
// hands an aircraft on to three kinds of position and says each by its own
// word; anything else is not a position it would name at all.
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

// The two ways "unable" is said: with the position the level is expected from,
// and with no name to give.
func TestUnableNamesThePositionTheLevelIsExpectedFrom(t *testing.T) {
	assert.Equal(t, "TEST123, unable, expect it from Shanwick.",
		unableLevelWords("TEST123", "Shanwick").In(contract.LanguageEnglish))
	assert.Equal(t, "TEST123, unable.", unableLevelWords("TEST123", "").In(contract.LanguageEnglish))
}

// A position with no channel published is contacted, but not tuned to: the
// pilot is sent somewhere, and nothing invented for the radio to dial.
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
