//go:build model

// The answering prompt against the model that will actually hear it.
//
// This is the suite that decided the design rather than one that confirms it.
// The same corpus put to the same model with hidden reasoning disabled answers
// the first two cases wrongly — the assigned level read as the transition
// altitude, and the handoff question refused outright — and answers them
// correctly with reasoning enabled. Nothing in the deterministic tests next
// door can show that, because they hand the parser a reply somebody wrote.
//
// It is behind a tag and out of `make gate` for the same reason the readback's
// is: the gate is hermetic and has to stay runnable on a machine with no model.
// This one is also slow in a way the others are not. The answer task is the one
// call in this console allowed to think, and a single case measures between 17
// and 75 seconds.
//
// What is asserted is which facts were chosen. Never the confidence, never the
// provider's prose, and never the reasoning — which the transport keeps out of
// the completion text entirely, so this suite could not see it if it tried.
package answer_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Repeats is how many times the corpus is put to the model.
//
// One, where the readback's corpus runs twice, and the difference is cost
// rather than confidence: a reasoning call is ten to fifty times a judge call,
// so a second pass over this corpus is another ten minutes of provider time.
// D45 is the reason a second pass is worth wanting — this provider does not
// reproduce its own answers at temperature zero — so the way to get one is
// `-count=2` on a run somebody is waiting for, rather than on every run.
const Repeats = 1

// perCase bounds one answering call.
//
// Above the 75 seconds a truncated case takes, because the transport's own
// 2048-token budget is what stops a long one and this deadline must not fire
// first: a timeout and a truncation are both Unanswered to a role, but only one
// of them is evidence about the prompt.
const perCase = 3 * time.Minute

// live is the provider as this package sees it. Deliberately not the model
// service: the cache, the concurrency bound and the diagnostic events belong to
// that package and are tested there. What is under test here is the prompt this
// package writes and the parser it reads the answer with.
type live struct {
	provider llm.Backend
	latency  time.Duration
	calls    int
	// last is the provider's own words for the most recent call, kept so an
	// answer this console could not read can be shown rather than described.
	last string
}

func (l *live) Invoke(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	started := time.Now()
	var result llm.ProviderResult
	var err error
	if request.Conversation != nil {
		result, err = l.provider.Chat(ctx, request.Task, *request.Conversation)
	} else {
		result, err = l.provider.Generate(ctx, request.Task, request.Prompt)
	}
	l.latency += time.Since(started)
	l.calls++
	if err != nil {
		l.last = err.Error()
		return contract.ModelResponse{}, err
	}
	l.last = result.Text
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: result.Text,
		Provider: l.provider.Name(), Model: result.Model, CompletedAt: time.Now().UTC(),
		ToolCalls: result.ToolCalls, Thinking: result.Thinking,
	}, nil
}

func TestCorpusAgainstTheRealModel(t *testing.T) {
	provider, name := llmtest.Open(t, perCase)
	t.Logf("corpus %s against %s, %d repeats, prompt %s",
		CorpusVersion, name, Repeats, answer.PromptVersion)

	var total time.Duration
	var calls int
	for _, this := range corpus {
		this := this
		t.Run(this.Name, func(t *testing.T) {
			asked := &live{provider: provider}
			for attempt := 1; attempt <= Repeats; attempt++ {
				ctx, cancel := context.WithTimeout(context.Background(), perCase)
				result, err := answer.Ask(ctx, answer.Request{
					Model: asked, Role: contract.RoleDelivery, Facts: this.Facts,
					Input: contract.Input{
						EventID: fmt.Sprintf("corpus-%s-%d", this.Name, attempt),
						Kind:    contract.InputPilotTranscript,
						Flight:  contract.FlightView{ID: "f-1", Callsign: "N123"},
						Transcript: &contract.Transcript{
							Text: this.Said, Confidence: 0.9, TurnID: "turn-1",
						},
					},
					StateVersion: uint64(attempt),
				})
				cancel()
				require.NoError(t, err, "the question itself must not fail")

				// Unanswered is reported apart from the wrong facts. One is this
				// console unable to use an answer and the other is the model
				// choosing differently, and they are fixed in different places.
				require.NotEqual(t, answer.Unanswered, result.Result,
					"attempt %d: below the gate, unreadable, or the provider did not finish.\n"+
						"  why: %s\n  said: %s\n  provider: %s",
					attempt, this.Why, this.Said, asked.last)

				assert.Equal(t, this.Want, result.Result,
					"attempt %d\n  why: %s\n  said: %s\n  provider: %s",
					attempt, this.Why, this.Said, asked.last)

				if this.Want == answer.Answered && len(this.Keys) > 0 {
					assert.ElementsMatch(t, this.Keys, result.Keys,
						"attempt %d: answered, but not the facts the role has to speak.\n"+
							"  why: %s\n  said: %s\n  provider: %s",
						attempt, this.Why, this.Said, asked.last)
				}
				for _, forbidden := range this.NotKeys {
					assert.NotContains(t, result.Keys, forbidden,
						"attempt %d: chose the fact this case exists to rule out.\n"+
							"  why: %s\n  provider: %s", attempt, this.Why, asked.last)
				}
				// Whatever the model chose, it may not have put a value on the
				// record. The role looks values up; a key carrying one is a
				// number this console did not write.
				for _, key := range result.Keys {
					assert.NotContains(t, key, ":",
						"a key came back with a value glued to it and reached the role: %q", key)
				}
			}
			total += asked.latency
			calls += asked.calls
			t.Logf("%s: %d calls, %s", this.Name, asked.calls, asked.latency.Round(time.Millisecond))
		})
	}
	t.Logf("%d calls, %s total, %s mean", calls, total.Round(time.Second),
		(total / time.Duration(max(calls, 1))).Round(time.Millisecond))
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
