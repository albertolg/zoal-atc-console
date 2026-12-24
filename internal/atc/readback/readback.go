// Package readback answers one question, for every controller, in the same
// words: did the pilot say back what they were told?
//
// It is shared where the rest of a controller deliberately is not. Intent
// classification belongs to a role because each role hears a different list of
// things — Tower's "going around" means nothing to Delivery. A readback is the
// opposite: it is a comparison between two pieces of text, the instruction that
// went out and the transmission that came back, and it has no role vocabulary
// in it at all. Seven packages each grew their own comparison and each grew its
// own way of being wrong — a model that did not fill a slot became a pilot who
// had not spoken, and every role rediscovered that separately, in a different
// place, after it had already told a pilot to say again something they had just
// said correctly.
//
// This package decides only whether the readback is good. What to say about it,
// what to reissue, which timer to set and which event to record stay in the
// role's own readback.go, because those are policy and policy is the thing a
// controller owns.
package readback

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PromptVersion changes whenever the prompt below does, so a console does not
// serve a cached verdict that was reached by asking a different question.
const PromptVersion = "readback-v5"

// minimumConfidence is the gate below which the model's answer is not used.
//
// It is deliberately higher than the intent judges', which sit at 0.65. A
// misread intent produces a "say again" and costs a pilot one transmission; a
// misread readback either confirms a clearance nobody repeated correctly or
// reissues one the pilot already has, and both of those are on the frequency
// for the rest of the flight.
const minimumConfidence = 0.7

// Result is what the check concluded. Three outcomes and not two: a model that
// failed, timed out or answered below the confidence gate has not said the
// readback was wrong, and treating it as wrong reissues clearances at pilots
// whenever the provider is slow.
type Result string

const (
	// Correct everything operationally significant came back.
	Correct Result = "correct"
	// Incorrect something came back wrong, or a required element never came
	// back at all. Verdict.Missing says which.
	Incorrect Result = "incorrect"
	// Unverified the console does not know. The role owns what to do about
	// it, and the safe answer is to ask the pilot rather than to decide.
	Unverified Result = "unverified"
)

// Instruction is what the controller transmitted, as the controller said it.
//
// Text is the whole transmission and not a list of extracted fields, because
// the words are what the pilot heard and the elements inside them are what the
// check is for. A role that has already reduced its instruction to fields has
// thrown away the thing being compared.
type Instruction struct {
	Text string
	// Spoken is Text as the pilot heard it, where that was another language.
	// It is only for the readback button, which says the instruction back in
	// the words the pilot heard; the check reads Text.
	Spoken string
	// Must names the elements this facility requires back, for the cases where
	// that is a rule rather than a reading of the words: the FAA wants every
	// item of a clearance read back, the Canadian order treats the transponder
	// code as the acknowledgement (TC AIM RAC 6.1). Empty means the check
	// decides from the instruction alone, which is the common case.
	Must []string
}

// Request is one readback question.
type Request struct {
	Model contract.LanguageModel
	Role  contract.Role
	// Instruction is what went out; Input carries what came back.
	Instruction Instruction
	Input       contract.Input
	// StateVersion separates two questions asked about one input across a
	// retry, so a reclaimed turn reuses the cached answer and a turn asked
	// against changed state does not.
	StateVersion uint64
}

// Verdict is the answer, with enough of the difference to say it on the radio.
//
// Element, Expected and Heard are the model's reading of what went wrong and
// are for the role's correction phraseology and its rejection event. They are
// never authority: the role speaks its own instruction back, never the model's
// idea of one.
type Verdict struct {
	Result     Result
	Element    string
	Expected   string
	Heard      string
	Missing    bool
	Confidence float64
}

// Correct reports the readback being good, and is the only accepting answer.
// Written as a method so no caller can accidentally accept Unverified by
// testing for "not incorrect".
func (v *Verdict) Correct() bool { return v.Result == Correct }

// Required is the category rule every controller applies to what it says.
//
// It is a category question rather than a decision at each call site because
// "must the pilot say this back" is answered by what kind of thing was said,
// and a controller that answers it differently in two places is a controller
// with a clearance nobody repeated. A role with a category of its own to add —
// Tower's go-around — says so where it builds transmissions, rather than
// forking this.
func Required(category contract.TransmissionCategory) bool {
	switch category {
	case contract.CategoryInstruction, contract.CategoryClearance:
		return true
	default:
		return false
	}
}

// Check asks whether the pilot read the instruction back.
//
// It never returns an error for anything the model did: a provider that failed,
// an answer that would not parse and an answer below the confidence gate are
// all Unverified, because they are the same fact — the console does not know —
// and a role should not have to write that branch three times. An error here
// means the caller asked a question that cannot be asked at all.
func Check(ctx context.Context, request Request) (Verdict, error) {
	// A readback made by pressing the button is the instruction said back
	// word for word, built from the instruction itself; there is nothing for
	// a model to compare. The press of a readback for a different
	// instruction — one since amended or corrected — is not a readback of
	// this one, and the console does not guess that it was.
	if matched, isReadback := pressed(request.Instruction, request.Input.Transcript); isReadback {
		if matched {
			return Verdict{Result: Correct, Confidence: 1}, nil
		}
		return Verdict{Result: Unverified}, nil
	}
	if request.Model == nil {
		return Verdict{}, fmt.Errorf("readback: language model is not configured")
	}
	if request.Input.Transcript == nil {
		return Verdict{}, fmt.Errorf("readback: input carries no transcript")
	}
	said := strings.TrimSpace(request.Instruction.Text)
	if said == "" {
		return Verdict{}, fmt.Errorf("readback: no instruction to check against")
	}

	// A name the controller said and the pilot spelled is given to the model
	// as the name, so "Delta Echo Alpha November, SYRIA4" is read as DEANS4
	// rather than as somebody called Syria.
	heard := *request.Input.Transcript
	heard.Text = spellNames(heard.Text, said)
	// And the controller's numbers are given to the model as numerals, the
	// form the transcriber already writes the pilot's in. The controller's
	// words are written for a voice, "flight level three eight zero", and at
	// FL380 out of Incheon the model read that as 3800 and called a correct
	// "flight level 380" wrong. The pilot's words stay exactly as heard.
	instruction := request.Instruction
	instruction.Text = numerals(said)
	prompt, err := compose(instruction, heard)
	if err != nil {
		return Verdict{}, err
	}
	response, err := request.Model.Invoke(ctx, contract.ModelRequest{
		ID: fmt.Sprintf("%s:%s:readback:%d",
			request.Input.EventID, request.Role, request.StateVersion),
		Role: request.Role, Task: contract.ModelTaskReadback,
		PromptVersion: PromptVersion, Prompt: prompt,
		Transcript: request.Input.Transcript.Text,
	})
	if err != nil {
		return Verdict{Result: Unverified}, nil
	}
	verdict := parse(response.Text)
	if verdict.Result == Correct {
		if expected, dropped := holdShortDropped(said, request.Input.Transcript.Text); dropped {
			// The model's "correct" with no hold short in the pilot's words.
			// Whether the words are there is not a language question, and
			// this answer is never asked of the model.
			return Verdict{
				Result: Incorrect, Element: "hold_short", Expected: expected,
				Missing: true, Confidence: verdict.Confidence,
			}, nil
		}
		if level, dropped := levelDropped(instruction.Text, request.Input.Transcript.Text); dropped {
			// And about the level: a level assigned and nowhere in the
			// pilot's words was never confirmed.
			return Verdict{
				Result: Incorrect, Element: "altitude", Expected: level,
				Missing: true, Confidence: verdict.Confidence,
			}, nil
		}
		if code, dropped := squawkDropped(instruction.Text, request.Input.Transcript.Text); dropped {
			// The same question about the code: the four digits inside a
			// frequency are not the code said back.
			return Verdict{
				Result: Incorrect, Element: "squawk", Expected: code,
				Missing: true, Confidence: verdict.Confidence,
			}, nil
		}
		if element, expected, other := otherProcedure(instruction.Text, heard.Text); other {
			// Another procedure's name, plainly there, and not the
			// controller's through the transcriber.
			return Verdict{
				Result: Incorrect, Element: element, Expected: expected,
				Confidence: verdict.Confidence,
			}, nil
		}
	}
	if verdict.Result == Incorrect && misquoted(verdict, instruction.Text) {
		// The model's reason is a value the controller never said. Whatever
		// it compared, it was not this instruction, so its "incorrect" is not
		// one a role can act on: the third answer, and the pilot is asked.
		return Verdict{Result: Unverified, Confidence: verdict.Confidence}, nil
	}
	return verdict, nil
}

// misquoted reports an "incorrect" whose expected value is a number the
// controller did not say, as said or as a flight level.
func misquoted(verdict Verdict, instruction string) bool {
	if verdict.Missing || verdict.Expected == "" {
		return false
	}
	expected, isNumber := spokenNumber(verdict.Expected)
	if !isNumber {
		return false
	}
	for _, said := range numbersIn(instruction) {
		if said == expected || asFlightLevel(said) == expected {
			return false
		}
	}
	return true
}
