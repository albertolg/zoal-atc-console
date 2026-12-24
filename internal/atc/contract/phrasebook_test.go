package contract_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const book = `
# A sentence, then its alternatives.
roger.
= copy.

contact {1}.
= contact {1}, good day.
`

func TestAPhrasebookSaysASentenceOneOfItsWays(t *testing.T) {
	b, err := contract.ParsePhrasebook(book)
	require.NoError(t, err)

	said := map[string]bool{}
	for i := range 50 {
		said[b.Vary(fmt.Sprintf("turn-%d:tx", i), "ACA252", "ACA252, contact Tower one one eight point seven.")] = true
	}
	assert.Equal(t, map[string]bool{
		"ACA252, contact Tower one one eight point seven.":           true,
		"ACA252, contact Tower one one eight point seven, good day.": true,
	}, said, "both ways are said, and the frequency is carried across untouched")
}

func TestAPhrasebookChoosesByTheTransmissionNotByChance(t *testing.T) {
	b := contract.MustPhrasebook(book)
	first := b.Vary("turn-7:tx", "ACA252", "ACA252, roger.")
	for range 20 {
		assert.Equal(t, first, b.Vary("turn-7:tx", "ACA252", "ACA252, roger."))
	}
}

func TestAPhrasebookLeavesAnythingElseAsItWas(t *testing.T) {
	b := contract.MustPhrasebook(book)
	for _, text := range []string{
		// A second instruction after the frequency is not the sentence.
		"ACA252, contact Tower one one eight point seven, hold short runway one four.",
		"ACA252, roger, say intentions.",
		// Addressed to somebody else, or to nobody.
		"WJA1, roger.",
		"Roger.",
	} {
		for i := range 20 {
			assert.Equal(t, text, b.Vary(fmt.Sprintf("turn-%d:tx", i), "ACA252", text))
		}
	}
}

func TestAPhrasebookRefusesAnAlternativeThatCouldChangeWhatWasSaid(t *testing.T) {
	for _, bad := range []string{
		"= copy.",                             // no sentence yet
		"contact {1}.\n= contact Tower.",      // drops the frequency
		"contact {1}.\n= contact {2}.",        // a value it has none for
		"roger.\n= roger, one two zero.\n",    // a number said in words
		"roger.\n= roger, maintain 120.\n",    // a number in digits
		"contact {2}.\n= contact {2}, bye.\n", // numbered out of order
		"contact {1} {1}.\n",                  // one value asked for twice in one sentence
	} {
		_, err := contract.ParsePhrasebook(bad)
		assert.Error(t, err, bad)
	}
}

func TestSaidVariesTheTransmissionByItsID(t *testing.T) {
	b := contract.MustPhrasebook(book)
	input := contract.Input{Flight: contract.FlightView{Callsign: "ACA252"}}
	outcome := contract.Outcome{Transmission: &contract.Transmission{ID: "turn-1:tx", Text: "ACA252, roger."}}
	said := b.Said(input, outcome)
	assert.Equal(t, b.Vary("turn-1:tx", "ACA252", "ACA252, roger."), said.Transmission.Text)
	assert.Equal(t, "ACA252, roger.", outcome.Transmission.Text, "the outcome it was given is not changed")
	assert.Nil(t, b.Said(input, contract.Outcome{}).Transmission)
}

// A transmission with nobody addressed to it is not varied: the book varies what
// is said after the callsign, and an aircraft the console has no callsign for
// has none.
func TestAPhrasebookVariesNothingWhenThereIsNoCallsign(t *testing.T) {
	b := contract.MustPhrasebook(book)
	for i := range 20 {
		assert.Equal(t, "roger.", b.Vary(fmt.Sprintf("turn-%d:tx", i), "  ", "roger."))
	}
}

// MustPhrasebook is for a book compiled into the binary, where a mistake is the
// build's and the console must not start saying half a sentence.
func TestABookTheBuildGotWrongStopsTheBuild(t *testing.T) {
	assert.Panics(t, func() { contract.MustPhrasebook("contact {2}.\n= contact {2}, bye.\n") })
}
