package contract_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words a pilot hears are written once per language and reviewed like a
// phrasebook. What is checked here is that a book cannot be built out of
// something that is not a set of sentences, and that what comes back out is
// the sentence asked for with its values in it.
func TestACatalogueIsEverySentenceInTheSetItWasGiven(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger.", "squawk": "squawk {code}."},
		contract.LanguageFrench:  {"roger": "reçu."},
	})
	require.NoError(t, err)

	// Sorted, because the order a map happens to give is not a sentence order:
	// a review of what a role can say has to read the same twice.
	assert.Equal(t, []string{"roger", "squawk"}, messages.Keys())
	assert.Empty(t, messages.Placeholders("roger"))
	assert.Equal(t, []string{"code"}, messages.Placeholders("squawk"))
	// A key English does not hold has no placeholders to list rather than
	// panicking: a role asking about its own mistake gets an empty answer.
	assert.Nil(t, messages.Placeholders("nonsense"))
}

func TestACatalogueWithNoEnglishToCheckAgainstIsRefused(t *testing.T) {
	// English is the canonical language: it holds every key, and a language
	// may only hold keys and placeholders English holds. With no English there
	// is nothing to check a translation against, and every sentence in it would
	// be unreviewed.
	_, err := contract.NewMessages(nil)
	assert.EqualError(t, err, "messages: no English")

	_, err = contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {},
	})
	assert.EqualError(t, err, "messages: no English")

	// A language this console has no words for cannot be a book either: a
	// pilot would be handed a language the console cannot speak the rest in.
	_, err = contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger."},
		"de":                     {"roger": "Roger."},
	})
	assert.ErrorContains(t, err, "is not a language this console speaks")
}

func TestASentenceIsSaidWithEveryValueItAsksFor(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {
			"squawk": "squawk {code} and standby {reason}.",
			"roger":  "roger.",
		},
	})
	require.NoError(t, err)

	// The order the values are given in does not matter.
	assert.Equal(t, "squawk 1200 and standby weather.", messages.Say(
		contract.LanguageEnglish, "squawk", "reason", "weather", "code", "1200"))
	assert.Equal(t, "squawk 7000 and standby weather.", messages.Say(
		contract.LanguageEnglish, "squawk", "code", "7000", "reason", "weather"))
	// Nothing else in the sentence is touched, including the braces' own text
	// where it is not a name.
	assert.Equal(t, "squawk {CODE} and standby weather.", messages.Say(
		contract.LanguageEnglish, "squawk", "reason", "weather", "code", "{CODE}"))

	// A sentence with no placeholders takes no arguments, and a key with
	// nothing to say is said as written.
	assert.Equal(t, "roger.", messages.Say(contract.LanguageEnglish, "roger"))
}

func TestASentenceThatCannotBeSaidIsAMistakeIntheroleNotOnTheRadio(t *testing.T) {
	// Every one of these would otherwise put something on the radio that is
	// not a sentence: the key itself, half a sentence with a value missing, or
	// a call with its arguments out of step.
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"squawk": "squawk {code}."},
	})
	require.NoError(t, err)

	assert.PanicsWithValue(t, `messages: no sentence "wilco"`, func() {
		messages.Say(contract.LanguageEnglish, "wilco")
	})
	assert.PanicsWithValue(t, `messages: "squawk" needs {code}`, func() {
		messages.Say(contract.LanguageEnglish, "squawk")
	})
	assert.PanicsWithValue(t, `messages: "squawk" given an odd number of arguments`, func() {
		messages.Say(contract.LanguageEnglish, "squawk", "code")
	})
}

func TestASetOfBooksIsReadFromTheDirectoryItSitsIn(t *testing.T) {
	// A role keeps one file per language beside its code, and a file that is
	// not a language's book is not read: a review copy, an editor's backup and
	// a README sitting in the same directory must not become sentences.
	files := fstest.MapFS{
		"messages/en.txt": {Data: []byte("roger = roger.\nsquawk = squawk {code}.\n")},
		"messages/fr.txt": {Data: []byte("roger = reçu.\n")},
		"messages/en.md":  {Data: []byte("not a book\n")},
	}
	messages := contract.MustMessages(files, "messages")
	assert.Equal(t, []string{"roger", "squawk"}, messages.Keys())
	assert.Equal(t, "reçu.", messages.Say(contract.LanguageFrench, "roger"))

	// A mistake here is the build's rather than the pilot's, so it stops the
	// console rather than being reported on a frequency.
	assert.Panics(t, func() { contract.MustMessages(files, "nowhere") })
	assert.Panics(t, func() {
		contract.MustMessages(fstest.MapFS{
			"messages/en.txt": {Data: []byte("roger =\n")},
		}, "messages")
	})
}

func TestAKeyIsTheNameOfASentenceAndNothingElse(t *testing.T) {
	// Lowercase letters, digits and underscores. Anything else is a line that
	// is not a key, and saying so at the line it is on is the difference
	// between a review and a guess.
	for _, line := range []string{"Roger = roger.", "say again = say again.", "say-again = x", " = roger."} {
		_, err := contract.ParseMessages(line)
		assert.Error(t, err, line)
		assert.ErrorContains(t, err, "messages line 1")
	}
	// A digit on its own is a key: the line number is what a review needs.
	book, err := contract.ParseMessages("0 = roger.")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"0": "roger."}, book)
}

func TestTheFirstLetterOfASentenceIsCapitalisedOrLowered(t *testing.T) {
	// Whichever script it is in: a sentence put at the front of another has to
	// read as a sentence, and the callsign already said before it is capital.
	for text, want := range map[string]string{
		"climb":      "Climb",
		"Climb":      "Climb",
		"écoutez":    "Écoutez",
		"Écoutez":    "Écoutez",
		"":           "",
		"  climb":    "  climb",
		"10 degrees": "10 degrees",
	} {
		assert.Equal(t, want, contract.Capitalised(text), "Capitalised(%q)", text)
	}
	for text, want := range map[string]string{
		"Climb":   "climb",
		"climb":   "climb",
		"Écoutez": "écoutez",
		"":        "",
	} {
		assert.Equal(t, want, contract.Uncapitalised(text), "Uncapitalised(%q)", text)
	}
	// What one does to the other: a callsign put back together after being
	// stripped off a sentence still reads as a sentence.
	assert.Equal(t, "Climb", contract.Capitalised(contract.Uncapitalised("Climb")))
}
