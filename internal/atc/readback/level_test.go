package readback_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// A readback with no level in it is incorrect, with the level missing, even
// when the model calls it correct. Out of Ottawa on 20 November AC42 answered
// a climb and a heading with the heading alone, and it was accepted.
func TestAReadbackWithoutTheLevelIsNeverCorrect(t *testing.T) {
	for _, c := range []struct {
		said, heard, expected string
	}{
		{
			"Air Canada forty-two, radar contact, one mile southwest of Ottawa, climb and maintain one three thousand, fly heading zero five five, vectors to TAKOL.",
			"FLY HEADING 055 VICTORS TO TACO, AIR CANADA 42.", "13000",
		},
		{"TEST123, descend and maintain three thousand.", "roger, test one two three", "3000"},
		{"TEST123, climb and maintain flight level three seven zero.", "climbing, test one two three", "flight level 370"},
		{"TEST123, turn left heading two six five, maintain three thousand, vectors ILS runway zero eight right approach.",
			"left two six five, vectors ILS, test one two three", "3000"},
		{"TEST123, descend via STAR to three thousand feet, cancel level restrictions.", "via the STAR, TEST123", "3000"},
	} {
		model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
		verdict := ask(t, model, readback.Instruction{Text: c.said}, c.heard)
		assert.Equal(t, readback.Incorrect, verdict.Result, c.heard)
		assert.Equal(t, "altitude", verdict.Element, c.heard)
		assert.True(t, verdict.Missing, c.heard)
		assert.Equal(t, c.expected, verdict.Expected, c.heard)
	}
}

// The rule decides only whether a level is there, and is generous about how
// the transcriber wrote it. A level read back wrong stays the model's.
func TestTheLevelRuleTakesOnlyTheLevelBeingAbsent(t *testing.T) {
	climb := readback.Instruction{Text: "Air Canada forty-two, climb and maintain one three thousand, fly heading zero five five, vectors to TAKOL."}
	for _, heard := range []string{
		"Climb and maintain 13000, flight heading 055, vector to Tango Alpha Kilo Oscar Lima, Air Canada 42.",
		"climb and maintain 13,000, heading 055, Air Canada 42",
		"up to one three thousand, heading zero five five, Air Canada 42",
		"one three zero zero zero, zero five five, Air Canada 42",
		"thirteen thousand, heading 055, Air Canada 42",
	} {
		model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
		assert.Equal(t, readback.Correct, ask(t, model, climb, heard).Result, heard)
	}

	model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
	level := readback.Instruction{Text: "TEST123, climb and maintain flight level three seven zero."}
	assert.Equal(t, readback.Correct, ask(t, model, level, "flight level three seven zero, test one two three").Result)
	model = &answering{body: `{"verdict":"correct","confidence":0.93}`}
	assert.Equal(t, readback.Correct, ask(t, model, level, "climbing FL370, test 123").Result)

	// A speed is not a level, and a level to expect is not one assigned.
	for _, said := range []string{
		"TEST123, cleared ILS runway zero eight right approach, maintain one seven zero knots until five mile final.",
		"TEST123, reduce speed to two one zero.",
		"TEST123, cleared to Wien airport as filed, expect flight level three seven zero one zero minutes after departure, squawk four five three six.",
	} {
		model := &answering{body: `{"verdict":"correct","confidence":0.93}`}
		verdict := ask(t, model, readback.Instruction{Text: said}, "as filed, squawk 4536, cleared ILS zero eight right, test one two three")
		assert.NotEqual(t, "altitude", verdict.Element, said)
	}

	// The model's own "incorrect" and "unverified" stand as they were.
	model = &answering{body: `{"verdict":"incorrect","confidence":0.9,"element":"altitude","expected":"13000","heard":"12000"}`}
	verdict := ask(t, model, climb, "climb and maintain 12000, heading 055, Air Canada 42")
	assert.Equal(t, readback.Incorrect, verdict.Result)
	assert.False(t, verdict.Missing)
	model = &answering{body: `{"verdict":"correct","confidence":0.2}`}
	assert.Equal(t, readback.Unverified, ask(t, model, climb, "heading 055, Air Canada 42").Result)
}
