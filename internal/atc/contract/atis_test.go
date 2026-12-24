package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A transcriber writes the same fact four ways and none of them is a letter
// until something normalises it. The letter is the last thing said, so the
// reading works backwards from the end and skips the word "information" that
// always sits in front of it.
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

		// The letter is not always the last word a pilot says, but it is always
		// the last one that is a letter.
		{"Bravo information", "B"},
		{"going to be information Quebec kilo", "K"},

		// A pilot who said nothing has not said the current letter, and a word
		// that is neither a letter nor in the alphabet is not a near miss.
		{"", ""},
		{"information", ""},
		{"have the current", ""},
		{"negative", ""},
		{"information three", ""},
	} {
		assert.Equal(t, test.want, contract.NormalizeInformationLetter(test.stated), "%q", test.stated)
	}
}

// A field broadcasting conditions without a letter is not something a pilot can
// report back, so a broadcast with no letter is not current, and no letter a
// pilot states can be the one being broadcast.
func TestABroadcastWithNoLetterIsNotOneAPilotCouldHaveHeard(t *testing.T) {
	silent := &contract.Broadcast{Facility: "CYYZ", FrequencyHz: 128_125_000}
	assert.False(t, silent.Current())
	assert.False(t, silent.Has("bravo"))
	assert.False(t, silent.Has(""), "a pilot who said nothing has not said the letter")

	broadcasting := &contract.Broadcast{Facility: "CYYZ", Letter: "B"}
	assert.True(t, broadcasting.Current())

	// Case and the phonetic word are both accepted, because a pilot says "Bravo"
	// and a transcriber may write either.
	for _, stated := range []string{"B", "b", "Bravo", "bravo", "BRAVO", "Information Bravo"} {
		assert.True(t, broadcasting.Has(stated), "%q is the letter being broadcast", stated)
	}
	for _, stated := range []string{"", "alpha", "C", "information", "the current one"} {
		assert.False(t, broadcasting.Has(stated), "%q is not the letter being broadcast", stated)
	}
}
