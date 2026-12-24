package readback_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// A readback with no hold short in it is incorrect, with the hold short
// missing, even when the model calls it correct: on its own corpus it called
// both of these correct.
func TestAReadbackWithoutTheHoldShortIsNeverCorrect(t *testing.T) {
	taxi := readback.Instruction{Text: "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14."}
	follow := readback.Instruction{Text: "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, follow the A320, hold short of runway 14."}
	for _, c := range []struct {
		instruction readback.Instruction
		heard       string
	}{
		{taxi, "runway two five via charlie alpha bravo, test one two three"},
		{follow, "following the A320, runway two five via charlie alpha bravo, TEST123"},
	} {
		model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
		verdict := ask(t, model, c.instruction, c.heard)
		assert.Equal(t, readback.Incorrect, verdict.Result, c.heard)
		assert.Equal(t, "hold_short", verdict.Element)
		assert.True(t, verdict.Missing)
		assert.Equal(t, "hold short of runway 14", verdict.Expected)
	}
}

// The rule decides only whether a hold short is there, and is generous about
// how the transcriber wrote it. Everything else stays the model's.
func TestTheHoldShortRuleTakesOnlyTheWordsBeingAbsent(t *testing.T) {
	taxi := readback.Instruction{Text: "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14."}
	for _, heard := range []string{
		"charlie alpha bravo, hold short one four, test one two three",
		"holding short runway 14, TEST123",
		"Holdshort 14 via CAB, test 123",
		"whole short one four, test one two three",
	} {
		model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
		assert.Equal(t, readback.Correct, ask(t, model, taxi, heard).Result, heard)
	}

	// No hold short was said, so none is owed.
	model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
	takeoff := readback.Instruction{Text: "TEST123, runway 25, cleared for takeoff."}
	assert.Equal(t, readback.Correct, ask(t, model, takeoff, "cleared for takeoff two five, test one two three").Result)

	// The model's own "incorrect" and "unverified" stand as they were.
	model = &answering{body: `{"verdict":"incorrect","confidence":0.9,"element":"taxi_route","expected":"C A B","heard":"C A"}`}
	verdict := ask(t, model, taxi, "runway two five via charlie alpha, test one two three")
	assert.Equal(t, "taxi_route", verdict.Element)
	model = &answering{body: `{"verdict":"correct","confidence":0.2}`}
	assert.Equal(t, readback.Unverified, ask(t, model, taxi, "runway two five via charlie alpha bravo").Result)
}
