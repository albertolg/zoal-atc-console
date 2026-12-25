package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A transcriber writes the letter in several ways. The reading works backwards
// from the end and skips the word "information".
func TestTheLetterAPilotSaidIsTheLastOneTheySaid(t *testing.T) {
	for _, test := range []struct {
		stated string
		want   string
	}{
		// The same fact written four ways.
		{"information Bravo", "B"},
		{"information B", "B"},
		{"Information bravo.", "B"},
		{"advise you have information Bravo", "B"},

		// Both spellings of a letter are said, and the table holds both.
		{"information Alfa", "A"},
		{"information Alpha", "A"},
		{"information Juliett", "J"},
		{"information X-ray", "X"},
		{"information Xray", "X"},

		// The letter is not always the last word, but it is the last word that
		// is a letter.
		{"Bravo information", "B"},
		{"going to be information Quebec kilo", "K"},

		// Silence, or words that are not in the alphabet, state no letter.
		{"", ""},
		{"information", ""},
		{"have the current", ""},
		{"negative", ""},
		{"information three", ""},
	} {
		assert.Equal(t, test.want, contract.NormalizeInformationLetter(test.stated), "%q", test.stated)
	}
}

// A pilot cannot report a broadcast that has no letter, so such a broadcast is
// not current and no stated letter matches it.
func TestABroadcastWithNoLetterIsNotOneAPilotCouldHaveHeard(t *testing.T) {
	silent := &contract.Broadcast{Facility: "CYYZ", FrequencyHz: 128_125_000}
	assert.False(t, silent.Current())
	assert.False(t, silent.Has("bravo"))
	assert.False(t, silent.Has(""), "a pilot who said nothing has not said the letter")

	broadcasting := &contract.Broadcast{Facility: "CYYZ", Letter: "B"}
	assert.True(t, broadcasting.Current())

	// Case does not matter, and both the letter and its phonetic word are
	// accepted.
	for _, stated := range []string{"B", "b", "Bravo", "bravo", "BRAVO", "Information Bravo"} {
		assert.True(t, broadcasting.Has(stated), "%q is the letter being broadcast", stated)
	}
	for _, stated := range []string{"", "alpha", "C", "information", "the current one"} {
		assert.False(t, broadcasting.Has(stated), "%q is not the letter being broadcast", stated)
	}
}
