package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A spoken turn tells a model its words came through a speech recogniser and
// that the one correction it may make is reading a misspelled word that is
// there as the word it is. It says, as plainly, that what is missing is missing
// and what differs is different: the first version invited reading through
// "words dropped", and a readback with no hold short was judged correct.
func TestATranscriptSaysHowThePilotsWordsArrived(t *testing.T) {
	spoken := (&contract.Transcript{Text: "C21 with you"}).Provenance()
	assert.Contains(t, spoken, "speech-to-text")
	assert.Contains(t, spoken, `"C21" for AC21`)
	assert.NotContains(t, spoken, "procedure, read it", "fixes and procedures are the readback check's to judge")
	assert.Contains(t, spoken, "That is the only correction to make")
	assert.Contains(t, spoken, "never changes what kind of transmission")
	assert.Contains(t, spoken, "missing is missing, not misheard")
	assert.Contains(t, spoken, "not a recognition error")
	assert.Contains(t, spoken, "never read as phraseology")
	assert.NotContains(t, spoken, "dropped", "nothing may be read as dropped by the recogniser")

	typed := (&contract.Transcript{Text: "rwy 24", Typed: true}).Provenance()
	assert.Contains(t, typed, "typed")
	assert.Contains(t, typed, "Never add what is not there.")
	assert.NotContains(t, typed, "speech-to-text")
}
