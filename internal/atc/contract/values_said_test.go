package contract_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestARunwayIsWalkedWithTheSeatsOwnSides(t *testing.T) {
	for ident, want := range map[string]string{
		"07L":   "zero seven port",
		"25R":   "two five starboard",
		"18C":   "one eight middle",
		"09":    "zero niner",
		"apron": "apron",
		"":      "",
	} {
		said := contract.SaidRunway(ident,
			contract.Literal("port"), contract.Literal("starboard"), contract.Literal("middle"))
		assert.Equal(t, want, said.In(contract.LanguageEnglish), ident)
	}
}

func TestANumberIsSaidInThousandsAndHundreds(t *testing.T) {
	for value, want := range map[int]string{
		12000: "one two grand",
		5000:  "five grand",
		2500:  "two grand 5 ton",
		800:   "8 ton",
		2550:  "two grand 5 ton",
		50:    "five zero",
		0:     "zero",
	} {
		said := contract.SaidThousands(value,
			func(count contract.Words) contract.Words { return contract.Then(count, " grand") },
			func(count int) contract.Words { return contract.Literal(fmt.Sprintf("%d ton", count)) })
		assert.Equal(t, want, said.In(contract.LanguageEnglish), "%d", value)
	}
}

func TestAWindIsSaidWithTheLinesASeatNames(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {
			"still": "no wind", "shifting": "shifting {speed}", "from": "from {direction}, {speed}",
			"peaks": "{wind}, peaks {speed}", "unit": "{speed} kt",
		},
	})
	require.NoError(t, err)
	bare := contract.WindLines{Calm: "still", Variable: "shifting", Steady: "from", Gusting: "peaks"}
	withUnit := bare
	withUnit.Unit = "unit"

	for _, test := range []struct {
		name  string
		wind  contract.Wind
		lines contract.WindLines
		want  string
	}{
		{"calm", contract.Wind{Calm: true}, withUnit, "no wind"},
		{"nothing reported", contract.Wind{DirectionDeg: 250}, bare, ""},
		{"variable at no speed", contract.Wind{Variable: true}, bare, ""},
		{"variable", contract.Wind{Variable: true, SpeedKts: 3}, bare, "shifting three"},
		{"steady", contract.Wind{DirectionDeg: 5, SpeedKts: 10}, bare, "from zero zero five, one zero"},
		{"steady with its unit", contract.Wind{DirectionDeg: 5, SpeedKts: 10}, withUnit, "from zero zero five, one zero kt"},
		{"gusting", contract.Wind{DirectionDeg: 250, SpeedKts: 10, GustKts: 15}, withUnit,
			"from two five zero, one zero kt, peaks one five kt"},
		{"a gust no stronger than the wind", contract.Wind{DirectionDeg: 250, SpeedKts: 10, GustKts: 10}, bare,
			"from two five zero, one zero"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, messages.Wind(test.wind, test.lines).In(contract.LanguageEnglish))
		})
	}
}

func TestLetterWord(t *testing.T) {
	for char, want := range map[rune]string{
		'A': "Alpha", 'B': "Bravo", 'J': "Juliett", 'W': "Whiskey", 'X': "Xray", 'Z': "Zulu",
		'a': "", '7': "", ' ': "",
	} {
		assert.Equal(t, want, contract.LetterWord(char), string(char))
	}
}

func TestLowercasedWordsAreLowercasedInEveryLanguage(t *testing.T) {
	name := contract.Kept("Tower", map[contract.Language]string{contract.LanguageFrench: "la Tour"})
	assert.Equal(t, "tower", contract.Lowercased(name).In(contract.LanguageEnglish))
	assert.Equal(t, "la tour", contract.Lowercased(name).In(contract.LanguageFrench))
}
