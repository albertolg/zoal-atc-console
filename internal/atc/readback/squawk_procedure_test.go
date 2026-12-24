package readback_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

func correctModel() *answering {
	return &answering{body: `{"verdict":"correct","confidence":0.93}`}
}

// A code whose digits came back only inside a frequency was never read back,
// even when the model calls it correct: on its own corpus it did, three runs
// in three.
func TestACodeInsideAFrequencyIsNotTheCode(t *testing.T) {
	clearance := readback.Instruction{Text: "TEST123, cleared to CYYZ as filed, departure frequency 128.4776, squawk 4776."}
	for _, heard := range []string{
		"cleared to CYYZ as filed, departure frequency one two eight point four seven seven six, test one two three",
		"cleared to CYYZ as filed, departure 128.4776, TEST123",
		"as filed, departure one two eight decimal four seven seven six, TEST123",
	} {
		verdict := ask(t, correctModel(), clearance, heard)
		assert.Equal(t, readback.Incorrect, verdict.Result, heard)
		assert.Equal(t, "squawk", verdict.Element)
		assert.Equal(t, "4776", verdict.Expected)
		assert.True(t, verdict.Missing)
	}

	// Said as written for a voice, the code is still the code.
	spoken := readback.Instruction{Text: "AC21, cleared to Vancouver, departure frequency one two eight point one seven five, squawk one zero seven zero."}
	assert.Equal(t, readback.Incorrect,
		ask(t, correctModel(), spoken, "cleared to Vancouver, one two eight point one seven five, AC21").Result)
}

// The code rule decides only that the code is absent, and is generous about
// how the transcriber wrote it.
func TestTheCodeRuleTakesOnlyTheCodeBeingAbsent(t *testing.T) {
	clearance := readback.Instruction{Text: "TEST123, cleared to CYYZ as filed, departure frequency 128.4776, squawk 4776."}
	for _, heard := range []string{
		"departure frequency one two eight point four seven seven six, squawk four seven seven six, TEST123",
		"128.4776, squat 4776, TEST123",
		"128.4776, code 4776, TEST123",
		"128.4776 and four seven seven six, TEST123",
		"128.4776, 4-7-7-6, TEST123",
	} {
		assert.Equal(t, readback.Correct, ask(t, correctModel(), clearance, heard).Result, heard)
	}

	// Live out of Ottawa, word for word.
	live := readback.Instruction{Text: "AC21, cleared to Vancouver Intl airport, CYOW four departure as filed, climb and " +
		"maintain one two thousand, departure frequency one two eight point one seven five, squawk one zero seven zero."}
	assert.Equal(t, readback.Correct, ask(t, correctModel(), live,
		"- Clear to Vancouver International Airport, Charlie Yankie Oscar Whiskey for departure as filed. "+
			"Climb and maintain 1/2000. Departure frequency 128.175. Squawk 1-0-7-0. I have information alpha AC21.").Result)

	// "Squawk VFR" and "squawk ident" carry no code to read back.
	assert.Equal(t, readback.Correct,
		ask(t, correctModel(), readback.Instruction{Text: "TEST123, squawk VFR, frequency change approved."}, "VFR, TEST123").Result)

	// A digit wrong is the model's call, and so is its own "incorrect".
	model := &answering{body: `{"verdict":"incorrect","confidence":0.9,"element":"squawk","expected":"4776","heard":"4775"}`}
	assert.Equal(t, "4775", ask(t, model, clearance, "128.4776, squawk 4775, TEST123").Heard)
}

// Another procedure's name is a wrong readback even when the model calls it
// correct: it did, two runs in three.
func TestAnotherProceduresNameIsAWrongReadback(t *testing.T) {
	arrival := readback.Instruction{Text: "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five."}
	for _, heard := range []string{
		"Descend via the MERIT four arrival, expect runway 25, Air Canada 21.",
		"descend via the MERIT4 arrival, Air Canada 21",
		"via the BOXUM 4 arrival, runway 25, AC21",
	} {
		verdict := ask(t, correctModel(), arrival, heard)
		assert.Equal(t, readback.Incorrect, verdict.Result, heard)
		assert.Equal(t, "procedure", verdict.Element)
		assert.Equal(t, "DEANS4 arrival", verdict.Expected)
		assert.False(t, verdict.Missing)
	}

	departure := readback.Instruction{Text: "TEST123, cleared to CYYZ via the BINI3C departure, squawk 4776."}
	verdict := ask(t, correctModel(), departure, "via the GODA2A departure, squawk 4776, TEST123")
	assert.Equal(t, readback.Incorrect, verdict.Result)
	assert.Equal(t, "procedure", verdict.Element)
}

// The procedure rule fires only on a different name plainly said, never on
// the controller's name through the transcriber.
func TestTheProcedureRuleLeavesTheControllersNameAlone(t *testing.T) {
	arrival := readback.Instruction{Text: "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five."}
	for _, heard := range []string{
		// The three live readbacks into Ottawa on 26 October.
		"Descend via the DENDS4 arrival, expect runway 25, Air Canada 21.",
		"Descent via the Delta Echo Alpha November, SYRIA4 arrival. Expect runway 25, Air Canada 21.",
		"Descend via the DEANS four arrival, expect runway two five, Air Canada 21.",
		// Spelled in part, and left to the model.
		"Descend via Delta Echo, SYRIA4 arrival, Air Canada 21",
		// No name, or no number: the model's.
		"descend via the four arrival, Air Canada 21",
		"descend via the arrival, Air Canada 21",
		// A departure named in an arrival's readback is not this rule's.
		"descend via the arrival, MERIT four departure, AC21",
	} {
		assert.Equal(t, readback.Correct, ask(t, correctModel(), arrival, heard).Result, heard)
	}

	// An airport's own departure, said as its identifier.
	field := readback.Instruction{Text: "AC21, cleared to Vancouver, CYOW four departure as filed."}
	for _, heard := range []string{
		"CYOW4 departure as filed, AC21",
		"Charlie Yankie Oscar Whiskey for departure as filed, AC21",
		"CYOU four departure as filed, AC21",
	} {
		assert.Equal(t, readback.Correct, ask(t, correctModel(), field, heard).Result, heard)
	}
}
