//go:build model

// The readback prompt against the model that will actually hear it.
//
// Everything else in this repository now hands a controller a prewritten
// verdict. That proves what each role does about an answer and nothing about
// whether this prompt can reach one, which is the whole of what moved here: the
// seven controllers used to do the comparison themselves, in code, with tests
// that ran in the gate. They do not any more, so this is where that evidence
// lives.
//
// It is behind a tag and out of `make gate` on purpose. The gate is hermetic
// and has to stay runnable on a machine with no model; this needs one, and its
// answer can change when nothing in this repository did — a different model, a
// different quantisation, a provider upgrade. `make test-model` runs it.
//
// What is asserted is the verdict and, where the case names one, the element.
// Never the confidence: a decimal that drifts by a hundredth is not a
// regression. The provider's prose around its JSON is not the result either.
package readback_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Repeats is how many times the corpus is put to the model.
//
// More than once because one lucky answer is not acceptance evidence. The
// provider is asked for temperature zero, so a second answer that differs from
// the first is itself the finding: this console would be deciding whether a
// pilot has their clearance on something that is not reproducible.
const Repeats = 2

func TestCorpusAgainstTheRealModel(t *testing.T) {
	provider, name := llmtest.Open(t, 3*time.Minute)
	t.Logf("corpus %s against %s, %d repeats", CorpusVersion, name, Repeats)

	for _, this := range corpus {
		this := this
		t.Run(this.Name, func(t *testing.T) {
			judge := llmtest.NewJudge(provider)
			for attempt := 1; attempt <= Repeats; attempt++ {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				verdict, err := readback.Check(ctx, readback.Request{
					Model: judge, Role: contract.RoleTower,
					Instruction: readback.Instruction{Text: this.Said, Must: this.Must},
					Input: contract.Input{
						EventID: fmt.Sprintf("corpus-%s-%d", this.Name, attempt),
						Kind:    contract.InputPilotTranscript,
						Flight:  contract.FlightView{ID: "f-1", Callsign: "TEST123"},
						Transcript: &contract.Transcript{
							Text: this.Heard, Confidence: 0.9, TurnID: "turn-1",
						},
					},
					StateVersion: uint64(attempt),
				})
				cancel()
				require.NoError(t, err, "the check itself must not fail")

				// Unverified is reported apart from a wrong verdict. One is the
				// model disagreeing and the other is this console being unable
				// to use its answer, and they are fixed in different places.
				require.NotEqual(t, readback.Unverified, verdict.Result,
					"attempt %d: below the gate or unreadable.\n  why: %s\n  said: %s\n  heard: %s\n  provider: %s",
					attempt, this.Why, this.Said, this.Heard, judge.Last())

				assert.Equal(t, this.Want, verdict.Result,
					"attempt %d\n  why: %s\n  said: %s\n  heard: %s\n  provider: %s",
					attempt, this.Why, this.Said, this.Heard, judge.Last())

				if this.Want == readback.Incorrect && this.Element != "" {
					// The element is what the role says on the radio, so a
					// verdict that refuses the right readback for the wrong
					// reason is still a finding. Compared loosely: the exact
					// word is the model's and the role translates it.
					assert.Contains(t,
						elementWord(verdict.Element),
						elementStem(this.Element),
						"attempt %d: refused, but not for the element the role has to answer.\n  provider: %s",
						attempt, judge.Last())
					assert.Equal(t, this.Missing, verdict.Missing,
						"attempt %d: said wrongly and never said have different answers on the radio.\n  provider: %s",
						attempt, judge.Last())
				}
			}
			t.Logf("%s: %s", this.Name, judge.Spent())
		})
	}
}

// elementWord is the model's element as one word, with its names for a
// procedure taken as one: "procedure_name", "arrival", "star", "sid".
func elementWord(element string) string {
	word := strings.ToLower(strings.ReplaceAll(element, " ", "_"))
	for _, procedure := range []string{"arrival", "departure", "star", "sid"} {
		if word == procedure || strings.HasPrefix(word, procedure+"_") {
			return "procedure"
		}
	}
	return word
}

// elementStem is the part of an element name a model is likely to agree on.
// "squawk" matches "squawk_code", "altitude" matches "altitude_ft".
func elementStem(element string) string {
	switch {
	case strings.Contains(element, "squawk"):
		return "squawk"
	case strings.Contains(element, "altitude"):
		return "altitude"
	case strings.Contains(element, "hold_short"):
		return "hold"
	case strings.Contains(element, "runway"):
		return "runway"
	default:
		return element
	}
}
