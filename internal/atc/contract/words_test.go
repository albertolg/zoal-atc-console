package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The shared mechanics of building Words: what each does with parts that say
// nothing and with the callsign in front.

func TestWordsThatSayNothingAreLeftOutOfASentence(t *testing.T) {
	// A seat fills a sentence from facts it may not have, so an empty part must
	// not leave a separator behind.
	tests := []struct {
		name  string
		want  string
		parts []contract.Words
	}{
		{
			name:  "every part says something",
			want:  "AC21, turn right heading two seven zero; climb and maintain six thousand",
			parts: []contract.Words{contract.Literal("AC21, turn right heading two seven zero"), contract.Literal("climb and maintain six thousand")},
		},
		{
			name:  "the last part says nothing",
			want:  "AC21, turn right heading two seven zero",
			parts: []contract.Words{contract.Literal("AC21, turn right heading two seven zero"), nil},
		},
		{
			name:  "a part in the middle says nothing",
			want:  "AC21, turn right heading two seven zero; climb and maintain six thousand",
			parts: []contract.Words{contract.Literal("AC21, turn right heading two seven zero"), contract.Literal(""), contract.Literal("climb and maintain six thousand")},
		},
		{
			name:  "nothing says anything",
			want:  "",
			parts: []contract.Words{nil, contract.Literal("")},
		},
		{
			name: "no parts at all",
			want: "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, contract.Joined("; ", test.parts...).In(contract.LanguageEnglish))
		})
	}
}

func TestAWordSaysWhatItIsGivenRatherThanBeingCleaned(t *testing.T) {
	// Joined leaves out only parts that say nothing. It does not trim, which
	// would hide a role that built its words wrong.
	assert.Equal(t, "a  ;  b", contract.Joined(" ; ", contract.Literal("a "), contract.Literal(" b")).In(contract.LanguageEnglish))
	assert.Equal(t, "x", contract.Joined(", ", nil, contract.Literal("x"), nil).In(contract.LanguageEnglish))
}

func TestASuffixIsOnlyAddedToWordsThatSaySomething(t *testing.T) {
	// An empty sentence must not become the suffix alone.
	assert.Equal(t, "roger, AC21.", contract.Then(contract.Literal("roger, AC21"), ".").In(contract.LanguageEnglish))
	assert.Empty(t, contract.Then(nil, ".").In(contract.LanguageEnglish))
	assert.Empty(t, contract.Then(contract.Literal(""), ".").In(contract.LanguageEnglish))
}

func TestWordsKeptWithTheStateFallBackToEnglish(t *testing.T) {
	// An instruction is repeated, corrected and reminded as it went out. A
	// language kept with the state wins; a language that was not kept, and an
	// empty kept string, fall back to the English every check reads.
	kept := contract.Kept("climb and maintain six thousand", map[contract.Language]string{
		contract.LanguageFrench:  "montez et maintenez six mille",
		contract.LanguageSpanish: "",
	})
	assert.Equal(t, "climb and maintain six thousand", kept.In(contract.LanguageEnglish))
	assert.Equal(t, "montez et maintenez six mille", kept.In(contract.LanguageFrench))
	assert.Equal(t, "climb and maintain six thousand", kept.In(contract.LanguageSpanish))
	// An unknown language is English, and nil words say nothing at all.
	assert.Equal(t, "climb and maintain six thousand", kept.In("de"))
	assert.Empty(t, contract.Words(nil).In(contract.LanguageFrench))
}

func TestAWordsSaidToAnAircraftCarriesItsCallsignOnce(t *testing.T) {
	tests := []struct {
		name     string
		callsign string
		words    contract.Words
		want     string
	}{
		{
			name:     "a callsign and something to say",
			callsign: "AC21",
			words:    contract.Literal("climb and maintain six thousand"),
			want:     "AC21, climb and maintain six thousand",
		},
		{
			// The words still go out, capitalised because they now open the
			// sentence.
			name:     "no callsign",
			callsign: "",
			words:    contract.Literal("climb and maintain six thousand"),
			want:     "Climb and maintain six thousand",
		},
		{
			name:     "a callsign and nothing to say",
			callsign: "AC21",
			words:    nil,
			want:     "AC21",
		},
		{
			// The callsign is trimmed.
			name:     "a callsign with spaces around it",
			callsign: "  AC21  ",
			words:    contract.Literal("climb"),
			want:     "AC21, climb",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, contract.Addressed(test.callsign, test.words).In(contract.LanguageEnglish))
		})
	}
}

func TestAddressingIsTakenOffAgainToSayItToTheSameAircraft(t *testing.T) {
	// The callsign comes off so that a reminder or correction can put it in
	// front again only once.
	words := contract.Addressed("AC21", contract.Literal("climb and maintain six thousand"))
	assert.Equal(t, "climb and maintain six thousand", contract.Unaddressed("AC21", words).In(contract.LanguageEnglish))

	// A sentence that was never addressed is left as it is rather than cut.
	assert.Equal(t, "climb and maintain six thousand", contract.Unaddressed("AC21", contract.Literal("climb and maintain six thousand")).In(contract.LanguageEnglish))
}

func TestTogetherIsOneTransmissionSaidFromWholeParts(t *testing.T) {
	// Each part was written to stand alone, with the callsign and a full stop.
	// Said together, the callsign opens the transmission once and the parts run
	// on as one sentence.
	first := contract.Addressed("AC21", contract.Literal("radar contact. One mile west."))
	second := contract.Addressed("AC21", contract.Literal("climb and maintain one two thousand."))

	assert.Equal(t,
		"AC21, radar contact. One mile west, climb and maintain one two thousand.",
		contract.Together("AC21", first, second).In(contract.LanguageEnglish))

	// A part that says nothing, or is only punctuation, is left out.
	assert.Equal(t, "AC21, radar contact. One mile west.", contract.Together("AC21", first, nil, contract.Literal(".")).In(contract.LanguageEnglish))
	assert.Empty(t, contract.Together("AC21").In(contract.LanguageEnglish))

	// With no callsign the parts still run on as one sentence, each opening
	// letter as it was written.
	assert.Equal(t, "radar contact, climb.", contract.Together("", contract.Literal("radar contact."), contract.Literal("climb.")).In(contract.LanguageEnglish))
}

func TestAPhraseKeepsWhatThePilotHeard(t *testing.T) {
	// A Phrase keeps the English that every check reads and the same words in
	// the other languages, so a repetition is said as it went out.
	words := contract.Words(func(language contract.Language) string {
		if language == contract.LanguageFrench {
			return "AC21, montez et maintenez six mille"
		}
		return "AC21, climb and maintain six thousand"
	})
	phrase := contract.PhraseOf(words)

	assert.Equal(t, "AC21, climb and maintain six thousand", phrase.Text)
	// English is the Text and is not kept again under Said.
	assert.Equal(t, "AC21, climb and maintain six thousand", phrase.Said[contract.LanguageSpanish])
	assert.NotContains(t, phrase.Said, contract.LanguageEnglish)

	// A Phrase read back is the words it was written from, in the language
	// asked for and English where it was not kept.
	kept := contract.Phrase{
		Text: "climb and maintain six thousand",
		Said: map[contract.Language]string{contract.LanguageFrench: "montez et maintenez six mille"},
	}
	assert.Equal(t, "climb and maintain six thousand", kept.Words().In(contract.LanguageEnglish))
	assert.Equal(t, "montez et maintenez six mille", kept.Words().In(contract.LanguageFrench))
	assert.Equal(t, "climb and maintain six thousand", kept.Words().In(contract.LanguageItalian))

	// Words with no translation keep only the English.
	require.Len(t, contract.PhraseOf(contract.Literal("say again")).Said, len(contract.Languages)-1)
}

func TestATransmissionRepeatsItselfInEveryLanguageItWentOutIn(t *testing.T) {
	// Text is English, which every check reads, and Spoken is what the pilot
	// hears. Words repeated later must keep both.
	spoken := contract.Transmission{
		Text:     "AC21, climb and maintain six thousand",
		Spoken:   "AC21, montez et maintenez six mille",
		Language: contract.LanguageFrench,
	}
	words := spoken.Words()
	assert.Equal(t, "AC21, montez et maintenez six mille", words.In(contract.LanguageFrench))
	assert.Equal(t, "AC21, climb and maintain six thousand", words.In(contract.LanguageEnglish))

	// Said in English only: Spoken is empty and every language hears Text.
	english := contract.Transmission{Text: "AC21, climb and maintain six thousand"}
	assert.Equal(t, "AC21, climb and maintain six thousand", english.Words().In(contract.LanguageFrench))

	// Every other language, for a seat whose messages are not to hand.
	every := contract.EveryOther(contract.Literal("say again"))
	assert.Len(t, every, len(contract.Languages)-1)
	assert.NotContains(t, every, contract.LanguageEnglish)
	for _, language := range contract.Languages {
		if !language.English() {
			assert.Equal(t, "say again", every[language])
		}
	}
}

func TestAValueIsSaidTheWayASeatWouldSayIt(t *testing.T) {
	// A value is said a digit at a time, as the language says each digit.
	assert.Equal(t, "four seven two niner", contract.SaidDigits("4729").In(contract.LanguageEnglish))
	assert.Equal(t, "cuatro siete dos nueve", contract.SaidDigits("4729").In(contract.LanguageSpanish))
	assert.Equal(t, "neuf", contract.SaidDigits("9").In(contract.LanguageFrench))
	// Anything that is not a digit is left out rather than said as silence.
	assert.Equal(t, "one two four", contract.SaidDigits("12-4").In(contract.LanguageEnglish))
	assert.Empty(t, contract.SaidDigits("").In(contract.LanguageEnglish))

	// A channel is said under the standard of the state: "point" under the
	// FAA and "decimal" under ICAO, whichever language is being spoken.
	assert.Equal(t, "one two four point five", contract.SaidFrequency(124_500_000, contract.StandardFAA).In(contract.LanguageEnglish))
	assert.Equal(t, "one two four decimal zero", contract.SaidFrequency(124_000_000, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Equal(t, "un deux quatre décimal six cinq", contract.SaidFrequency(124_650_000, contract.StandardICAO).In(contract.LanguageFrench))
	assert.Empty(t, contract.SaidFrequency(0, contract.StandardICAO).In(contract.LanguageEnglish))
	assert.Empty(t, contract.SaidFrequency(0, contract.StandardICAO).In(contract.LanguageFrench))

	// Italian says a whole number as one word; every other language says the
	// count a digit at a time.
	assert.Equal(t, "seven", contract.Thousands(7).In(contract.LanguageEnglish))
	assert.Equal(t, "dodicimila", contract.Thousands(12).In(contract.LanguageItalian))
	assert.Equal(t, "mille", contract.Thousands(1).In(contract.LanguageItalian))
	// Outside the range Italian has words for, the count is said as digits.
	assert.Equal(t, "uno cinque zero", contract.Thousands(150).In(contract.LanguageItalian))
	assert.Equal(t, "zero", contract.Thousands(0).In(contract.LanguageItalian))
}

// Words kept with the state may be said again by a seat without its messages to
// hand, so they are kept in every language the seat has every sentence in.
// English is already the Text.
func TestEveryLanguageKeptIsEveryLanguageNotAlreadyKept(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger.", "squawk": "squawk {code}."},
		contract.LanguageFrench:  {"roger": "reçu.", "squawk": "code {code}."},
		contract.LanguageSpanish: {"roger": "copiado."},
	})
	require.NoError(t, err)

	kept := messages.EveryLanguage(func(language contract.Language) string {
		return "in " + language.Code()
	})

	assert.Equal(t, map[contract.Language]string{contract.LanguageFrench: "in fr"}, kept,
		"only French is written all the way through, and English is already the Text")

	// A seat with no translations keeps nothing.
	english, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger."},
	})
	require.NoError(t, err)
	assert.Empty(t, english.EveryLanguage(contract.Literal("anything")))
}

// Values are filled in when a sentence is said: a published name is the same in
// every language, and Words are said in the language asked for. Anything else
// is a mistake in code, and panics.
func TestASentenceIsFilledInWhenItIsSaid(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {
			"climb":  "Climb to {altitude}.",
			"squawk": "Squawk {code}, {altitude}",
			"roger":  "Roger",
		},
		contract.LanguageFrench: {
			"climb":  "Montez à {altitude}.",
			"squawk": "Code {code}, {altitude}",
			"roger":  "Reçu",
		},
	})
	require.NoError(t, err)

	// A string value is the same in every language.
	climb := messages.Line("climb", "altitude", "flight level three eight zero")
	assert.Equal(t, "Climb to flight level three eight zero.", climb.In(contract.LanguageEnglish))

	// A sentence as a value is said in the same language as the one around it.
	broadcast := messages.Line("squawk",
		"code", contract.Literal("2341"),
		"altitude", messages.Line("roger"))
	assert.Equal(t, "Squawk 2341, Roger", broadcast.In(contract.LanguageEnglish))
	assert.Equal(t, "Code 2341, Reçu", broadcast.In(contract.LanguageFrench),
		"both sentences are the pilot's language, not just the outer one")

	// A language the seat has no sentences in gets English for both.
	assert.Equal(t, "Squawk 2341, Roger", broadcast.In(contract.LanguageSpanish))

	// A missing value, and one of the wrong type, panic.
	assert.PanicsWithValue(t, `messages: "squawk" needs {altitude}`,
		func() { messages.Line("squawk", "code", "2341").In(contract.LanguageEnglish) })
	assert.PanicsWithValue(t, `messages: "climb" given an odd number of arguments`,
		func() { messages.Line("climb", "altitude").In(contract.LanguageEnglish) })
	assert.PanicsWithValue(t, `messages: "climb" given a int`,
		func() { messages.Line("climb", "altitude", 38000).In(contract.LanguageEnglish) })
}
