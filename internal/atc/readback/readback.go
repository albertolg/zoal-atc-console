// Package readback answers one question for every controller: did the pilot say
// back what they were told?
//
// It is shared, unlike intent classification, because a readback has no role
// vocabulary in it. It compares two texts, the instruction that went out and
// the transmission that came back.
//
// This package decides only whether the readback is good. What to say about it,
// what to reissue, which timer to set and which event to record are policy, and
// stay in the role's own readback.go.
package readback

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PromptVersion changes whenever the prompt does, so that a cached verdict
// reached by a different question is not served.
const PromptVersion = "readback-v5"

// minimumConfidence is the gate below which the model's answer is not used.
//
// It is higher than the intent judges' 0.65. A misread intent costs a pilot one
// "say again", while a misread readback confirms a clearance nobody repeated
// correctly or reissues one the pilot already has.
const minimumConfidence = 0.7

// Result is what the check concluded. There are three outcomes because a model
// that failed, timed out or answered below the confidence gate has not said the
// readback was wrong, and treating it as wrong would reissue clearances
// whenever the provider is slow.
type Result string

const (
	// Correct means everything operationally significant came back.
	Correct Result = "correct"
	// Incorrect means something came back wrong, or a required element never
	// came back at all. Verdict.Missing says which.
	Incorrect Result = "incorrect"
	// Unverified means the console does not know. The role decides what to do
	// about it, and the safe answer is to ask the pilot.
	Unverified Result = "unverified"
)

// Instruction is what the controller transmitted, as the controller said it.
// Text is the whole transmission and not a list of extracted fields, because
// the words are what the pilot heard and what the readback is compared with.
type Instruction struct {
	Text string
	// Spoken is Text as the pilot heard it, where that was another language.
	// It is only for the readback button, which says the instruction back in
	// the words the pilot heard; the check reads Text.
	Spoken string
	// Must names the elements this facility requires back, where that is a rule
	// rather than a reading of the words: the FAA wants every item of a
	// clearance read back, the Canadian order treats the transponder code as
	// the acknowledgement (TC AIM RAC 6.1). Empty, the common case, means the
	// check decides from the instruction alone.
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
// Element, Expected and Heard are the model's reading of what went wrong, for
// the role's correction phraseology and its rejection event. They are never
// authority: the role repeats its own instruction, never the model's version of
// it.
type Verdict struct {
	Result     Result
	Element    string
	Expected   string
	Heard      string
	Missing    bool
	Confidence float64
}

// Correct reports the readback being good, and is the only accepting answer. It
// is a method so that no caller accepts Unverified by testing for "not
// incorrect".
func (v *Verdict) Correct() bool { return v.Result == Correct }

// Required reports whether a transmission of this category must be read back.
// It is decided by category in one place so that a controller cannot answer it
// differently at two call sites. A role that adds a category of its own, such
// as Tower's go-around, does so where it builds transmissions.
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
// A provider that failed, an answer that would not parse and an answer below
// the confidence gate are all Unverified and not errors, because in each the
// console simply does not know. An error means the caller asked a question that
// cannot be asked at all.
func Check(ctx context.Context, request Request) (Verdict, error) {
	// A pressed readback is built from the instruction itself, so there is
	// nothing for a model to compare. A press for a different instruction, such
	// as one since amended, is not a readback of this one.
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

	// A name the controller said and the pilot spelled is given to the model as
	// the name, so "Delta Echo Alpha November, SYRIA4" is read as DEANS4.
	heard := *request.Input.Transcript
	heard.Text = spellNames(heard.Text, said)
	// The controller's numbers are written for a voice, and a model may misread
	// "flight level three eight zero" as 3800. They are given as numerals, the
	// form the transcriber already writes the pilot's in. Apart from a spelled
	// name, the pilot's words stay as heard.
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
			// Whether the hold short is in the pilot's words is decided in
			// code, whatever the model said.
			return Verdict{
				Result: Incorrect, Element: "hold_short", Expected: expected,
				Missing: true, Confidence: verdict.Confidence,
			}, nil
		}
		if level, dropped := levelDropped(instruction.Text, request.Input.Transcript.Text); dropped {
			// Likewise for a level that was assigned and appears nowhere in the
			// pilot's words.
			return Verdict{
				Result: Incorrect, Element: "altitude", Expected: level,
				Missing: true, Confidence: verdict.Confidence,
			}, nil
		}
		if code, dropped := squawkDropped(instruction.Text, request.Input.Transcript.Text); dropped {
			// Likewise for the code. Its four digits inside a frequency are not
			// the code said back.
			return Verdict{
				Result: Incorrect, Element: "squawk", Expected: code,
				Missing: true, Confidence: verdict.Confidence,
			}, nil
		}
		if element, expected, other := otherProcedure(instruction.Text, heard.Text); other {
			// The pilot plainly named another procedure, allowing for the
			// transcriber.
			return Verdict{
				Result: Incorrect, Element: element, Expected: expected,
				Confidence: verdict.Confidence,
			}, nil
		}
	}
	if verdict.Result == Incorrect && misquoted(verdict, instruction.Text) {
		// The model's reason is a value the controller never said, so it did
		// not compare this instruction and its "incorrect" cannot be acted on.
		// The pilot is asked instead.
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
