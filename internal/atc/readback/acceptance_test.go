//go:build model

// The readback prompt against a real model.
//
// Controller tests are given a prewritten verdict, which proves what each role
// does about an answer and not whether this prompt can reach one. This corpus
// is the evidence for that.
//
// It is behind a build tag because `make gate` must run on a machine with no
// model, and because the answer can change with the model, its quantisation or
// its provider when nothing in this repository did. `make test-model` runs it.
//
// The verdict is asserted and, where the case names one, the element. The
// confidence is not, because it drifts, and neither is the provider's prose
// around its JSON.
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

// Repeats is how many times the corpus is put to the model. The provider is
// asked for temperature zero, so a second answer that differs from the first
// means the verdict is not reproducible, which is itself a failure.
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

				// Unverified is reported apart from a wrong verdict: one is an
				// answer the console could not use, the other a model that
				// disagrees, and they are fixed in different places.
				require.NotEqual(t, readback.Unverified, verdict.Result,
					"attempt %d: below the gate or unreadable.\n  why: %s\n  said: %s\n  heard: %s\n  provider: %s",
					attempt, this.Why, this.Said, this.Heard, judge.Last())

				assert.Equal(t, this.Want, verdict.Result,
					"attempt %d\n  why: %s\n  said: %s\n  heard: %s\n  provider: %s",
					attempt, this.Why, this.Said, this.Heard, judge.Last())

				if this.Want == readback.Incorrect && this.Element != "" {
					// The element is what the role says on the radio, so
					// refusing for the wrong reason is also a failure. It is
					// compared loosely because the exact word is the model's
					// and the role translates it.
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
// procedure ("procedure_name", "arrival", "star", "sid") reduced to
// "procedure".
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
