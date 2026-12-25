package contract_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A set of messages has to hold sentences, and gives back the one asked for
// with its values filled in.
func TestACatalogueIsEverySentenceInTheSetItWasGiven(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger.", "squawk": "squawk {code}."},
		contract.LanguageFrench:  {"roger": "reçu."},
	})
	require.NoError(t, err)

	// Sorted, so that a listing reads the same every time.
	assert.Equal(t, []string{"roger", "squawk"}, messages.Keys())
	assert.Empty(t, messages.Placeholders("roger"))
	assert.Equal(t, []string{"code"}, messages.Placeholders("squawk"))
	// An unknown key has no placeholders and does not panic.
	assert.Nil(t, messages.Placeholders("nonsense"))
}

func TestACatalogueWithNoEnglishToCheckAgainstIsRefused(t *testing.T) {
	// English holds every key and placeholder that a translation is checked
	// against, so there has to be one.
	_, err := contract.NewMessages(nil)
	assert.EqualError(t, err, "messages: no English")

	_, err = contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {},
	})
	assert.EqualError(t, err, "messages: no English")

	// Only a language this console speaks is accepted.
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
	// Each of these would otherwise put something on the radio that is not a
	// whole sentence, so it panics.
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
	// A role keeps one file per language beside its code, and other files in
	// the directory are ignored.
	files := fstest.MapFS{
		"messages/en.txt": {Data: []byte("roger = roger.\nsquawk = squawk {code}.\n")},
		"messages/fr.txt": {Data: []byte("roger = reçu.\n")},
		"messages/en.md":  {Data: []byte("not a book\n")},
	}
	messages := contract.MustMessages(files, "messages")
	assert.Equal(t, []string{"roger", "squawk"}, messages.Keys())
	assert.Equal(t, "reçu.", messages.Say(contract.LanguageFrench, "roger"))

	// A mistake in the files stops the console at start-up.
	assert.Panics(t, func() { contract.MustMessages(files, "nowhere") })
	assert.Panics(t, func() {
		contract.MustMessages(fstest.MapFS{
			"messages/en.txt": {Data: []byte("roger =\n")},
		}, "messages")
	})
}

func TestAKeyIsTheNameOfASentenceAndNothingElse(t *testing.T) {
	// A key is lowercase letters, digits and underscores. An error names the
	// line it is on.
	for _, line := range []string{"Roger = roger.", "say again = say again.", "say-again = x", " = roger."} {
		_, err := contract.ParseMessages(line)
		assert.Error(t, err, line)
		assert.ErrorContains(t, err, "messages line 1")
	}
	// A digit on its own is a key.
	book, err := contract.ParseMessages("0 = roger.")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"0": "roger."}, book)
}

func TestTheFirstLetterOfASentenceIsCapitalisedOrLowered(t *testing.T) {
	// Both work in any script the messages use.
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
	// One undoes the other.
	assert.Equal(t, "Climb", contract.Capitalised(contract.Uncapitalised("Climb")))
}
