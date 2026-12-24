package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestALanguageIsReadFromWhateverTheClientWrote(t *testing.T) {
	assert.Equal(t, contract.LanguageFrench, contract.LanguageOf("fr"))
	assert.Equal(t, contract.LanguageFrench, contract.LanguageOf("FR-ca"))
	assert.Equal(t, contract.LanguageSpanish, contract.LanguageOf("es_MX"))
	// Nobody wrote German yet, and a pilot who asks for it is not answered
	// in silence.
	assert.Equal(t, contract.LanguageEnglish, contract.LanguageOf("de"))
	assert.Equal(t, contract.LanguageEnglish, contract.LanguageOf(""))
	assert.True(t, contract.Language("").English())
}

func TestNumbersAreSaidInTheLanguageAskedFor(t *testing.T) {
	assert.Equal(t, "four seven two niner", contract.LanguageEnglish.Digits("4729"))
	assert.Equal(t, "cuatro siete dos nueve", contract.LanguageSpanish.Digits("4729"))
	assert.Equal(t, "quatre sept deux neuf", contract.LanguageFrench.Digits("4729"))
	assert.Equal(t, "quattro sette due nove", contract.LanguageItalian.Digits("4729"))

	assert.Equal(t, "one two four point six five",
		contract.LanguageEnglish.Frequency(124_650_000, contract.StandardFAA))
	assert.Equal(t, "uno dos cuatro decimal seis cinco",
		contract.LanguageSpanish.Frequency(124_650_000, contract.StandardFAA))
	assert.Equal(t, "un deux quatre décimal six cinq",
		contract.LanguageFrench.Frequency(124_650_000, contract.StandardICAO))
	assert.Equal(t, "uno due quattro decimali sei cinque",
		contract.LanguageItalian.Frequency(124_650_000, contract.StandardICAO))
	assert.Empty(t, contract.LanguageFrench.Frequency(0, contract.StandardICAO))
}

// A channel with no fraction is said with a zero after the separator, in every
// language: 118.000 is "un un huit décimal zéro", not a separator with nothing
// after it, which is how a French pilot hears a partial.
func TestAChannelWithNoFractionIsSaidWithItsZero(t *testing.T) {
	assert.Equal(t, "one one eight point zero",
		contract.LanguageEnglish.Frequency(118_000_000, contract.StandardFAA))
	assert.Equal(t, "un un huit décimal zéro",
		contract.LanguageFrench.Frequency(118_000_000, contract.StandardICAO))
	assert.Equal(t, "uno uno ocho decimal cero",
		contract.LanguageSpanish.Frequency(118_000_000, contract.StandardFAA))
	assert.Equal(t, "uno uno otto decimali zero",
		contract.LanguageItalian.Frequency(118_000_000, contract.StandardICAO))
}

// With no published telephony table there is nothing to say a designator from,
// so the callsign is said exactly as written rather than guessed at; and an
// aircraft with no callsign is not spelled out of nothing.
func TestACallsignIsSaidAsWrittenWhenThereIsNothingToSayItFrom(t *testing.T) {
	assert.Equal(t, "DAL141", contract.LanguageFrench.Callsign(nil, "DAL141"))
	assert.Empty(t, contract.LanguageFrench.Callsign(nil, ""))

	// A table that holds nothing still has the alphabet, and the callsign is
	// still said in the pilot's digits.
	none := contract.TelephonyFunc(func(string) (string, bool) { return "", false })
	assert.Equal(t, "Alfa Charlie deux un", contract.LanguageFrench.Callsign(none, "AC21"))
}

func TestACallsignKeepsItsTelephonyAndAlphabetInEveryLanguage(t *testing.T) {
	telephony := contract.TelephonyFunc(func(designator string) (string, bool) {
		return "DELTA", designator == "DAL"
	})
	assert.Equal(t, "Delta one forty-one", contract.LanguageEnglish.Callsign(telephony, "DAL141"))
	assert.Equal(t, "Delta uno cuatro uno", contract.LanguageSpanish.Callsign(telephony, "DAL141"))
	assert.Equal(t, "Alfa Charlie deux un", contract.LanguageFrench.Callsign(telephony, "AC21"))
	assert.Equal(t, "Delta uno quattro uno", contract.LanguageItalian.Callsign(telephony, "DAL141"))
}

// The callsign at the front is said the radio's way in both renderings, each
// in its own language.
func TestOnTheRadioSaysTheCallsignInBothLanguages(t *testing.T) {
	telephony := contract.TelephonyFunc(func(designator string) (string, bool) {
		return "DELTA", designator == "DAL"
	})
	input := contract.Input{Flight: contract.FlightView{Callsign: "DAL141", Language: contract.LanguageFrench}}
	transmission := contract.Say(contract.RoleDelivery, input, contract.CategoryAdvisory, "DAL141, roger.", false)
	contract.Speaking(transmission, contract.LanguageFrench, "DAL141, reçu.")

	outcome := contract.OnTheRadio(telephony, input, contract.Outcome{Transmission: transmission})
	assert.Equal(t, "Delta one forty-one, roger.", outcome.Transmission.Text)
	assert.Equal(t, "Delta un quatre un, reçu.", outcome.Transmission.Spoken)
	assert.Equal(t, contract.LanguageFrench, outcome.Transmission.SaidIn())
}

func TestEnglishWordsAreNotSaidTwice(t *testing.T) {
	transmission := &contract.Transmission{Text: "AC21, roger."}
	contract.Speaking(transmission, contract.LanguageEnglish, "AC21, copy.")
	contract.Speaking(transmission, contract.LanguageFrench, "AC21, roger.")
	assert.Empty(t, transmission.Spoken)
	assert.Equal(t, "AC21, roger.", transmission.Said())
	assert.Equal(t, contract.LanguageEnglish, transmission.SaidIn())
}

func TestACatalogueTranslationUsesItsSentencesPlaceholders(t *testing.T) {
	english, err := contract.ParseMessages("squawk = squawk {code}\nroger = roger.\n")
	require.NoError(t, err)

	_, err = contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: english,
		contract.LanguageFrench:  {"squawk": "transpondeur {code} {level}"},
	})
	assert.ErrorContains(t, err, "placeholders")

	_, err = contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: english,
		contract.LanguageFrench:  {"wilco": "wilco"},
	})
	assert.ErrorContains(t, err, "not an English key")

	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: english,
		contract.LanguageFrench:  {"squawk": "transpondeur {code}"},
	})
	require.NoError(t, err)
	assert.False(t, messages.Speaks(contract.LanguageFrench))
	assert.Equal(t, []string{"roger"}, messages.Missing(contract.LanguageFrench))
	assert.Equal(t, "transpondeur un", messages.Say(contract.LanguageFrench, "squawk", "code", "un"))
	// A sentence nobody translated is said in English rather than not said.
	assert.Equal(t, "roger.", messages.Say(contract.LanguageFrench, "roger"))
	assert.Panics(t, func() { messages.Say(contract.LanguageEnglish, "wilco") })
}

func TestACatalogueLineIsAKeyAndItsWords(t *testing.T) {
	_, err := contract.ParseMessages("roger\n")
	assert.Error(t, err)
	_, err = contract.ParseMessages("roger = roger.\nroger = copy.\n")
	assert.ErrorContains(t, err, "twice")
	book, err := contract.ParseMessages("# a comment\n\nstand_by = stand by.\n")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"stand_by": "stand by."}, book)
}

type recorded []contract.Exchange

func (r recorded) Recent(context.Context, string, int) ([]contract.Exchange, error) { return r, nil }

// "Say again" repeats the last transmission in the language the pilot heard
// it in, and its English stays what a model reads.
func TestSayAgainIsSaidInTheLanguageItWasHeardIn(t *testing.T) {
	exchanges := recorded{{
		Controller: "AC21, roger.", Spoken: "AC21, reçu.", Language: contract.LanguageFrench,
		By: contract.RoleGround,
	}}
	said, found := contract.LastSaidWords(context.Background(), exchanges, "f", contract.RoleGround)
	require.True(t, found)
	assert.Equal(t, "AC21, reçu.", said.In(contract.LanguageFrench))
	assert.Equal(t, "AC21, roger.", said.In(contract.LanguageEnglish))
	english, _ := contract.LastSaid(context.Background(), exchanges, "f", contract.RoleGround)
	assert.Equal(t, "AC21, roger.", english)
}

// Italian says an altitude's thousands as one whole number (ENAC ATM-08B);
// every other language says the count a digit at a time before its own word.
func TestThousandsAreSaidTheWayTheLanguageSaysThem(t *testing.T) {
	for count, said := range map[int]string{
		1: "mille", 3: "tremila", 12: "dodicimila", 17: "diciassettemila",
		20: "ventimila", 21: "ventunomila", 23: "ventitremila", 28: "ventottomila", 41: "quarantunomila",
	} {
		assert.Equal(t, said, contract.LanguageItalian.Thousands(count))
	}
	assert.Equal(t, "one two", contract.LanguageEnglish.Thousands(12))
	assert.Equal(t, "uno dos", contract.LanguageSpanish.Thousands(12))
	assert.Equal(t, "un deux", contract.LanguageFrench.Thousands(12))
}

// A role speaks the pilot's language only where every one of its sentences is
// written in it, and a button reads back words only where they are not English.
func TestARoleSpeaksALanguageItHasEverySentenceIn(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger"},
		contract.LanguageFrench:  {"roger": "reçu"},
		contract.LanguageSpanish: {},
	})
	require.NoError(t, err)
	asked := func(language contract.Language) contract.Input {
		return contract.Input{Flight: contract.FlightView{Language: language}}
	}

	assert.Equal(t, contract.LanguageFrench, messages.SpokenFor(asked(contract.LanguageFrench)).Flight.Language)
	assert.Equal(t, contract.LanguageEnglish, messages.SpokenFor(asked(contract.LanguageSpanish)).Flight.Language)

	assert.Equal(t, "reçu", messages.HeardIn(asked(contract.LanguageFrench), messages.Line("roger")))
	assert.Empty(t, messages.HeardIn(asked(contract.LanguageSpanish), messages.Line("roger")))
	assert.Empty(t, messages.HeardIn(asked(""), messages.Line("roger")))
	assert.Empty(t, messages.HeardIn(asked(contract.LanguageFrench), nil))
}
