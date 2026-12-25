//go:build model

// The answering prompt against the real model.
//
// The deterministic tests hand the parser a prewritten reply, so only this
// suite shows whether the prompt can reach the right facts. The answer task
// needs hidden reasoning: without it the model reads the assigned level as the
// transition altitude and refuses the handoff question.
//
// It is behind a tag and out of `make gate` because the gate must run on a
// machine with no model. It is also slow, since one reasoning call can take
// over a minute.
//
// It asserts which facts were chosen, never the confidence, the provider's
// prose or the reasoning, which the transport keeps out of the completion.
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

// Repeats is how many times the corpus is put to the model. It is one because a
// reasoning call is far slower than a judge call. The provider does not
// reproduce its own answers at temperature zero, so use `-count=2` for a second
// pass.
const Repeats = 1

// perCase bounds one answering call. It is long enough that the transport's
// token budget stops a runaway answer first: a timeout and a truncation are
// both Unanswered to a role, but only a truncation is evidence about the
// prompt.
const perCase = 3 * time.Minute

// live is the provider as this package sees it, without the model service's
// cache, concurrency bound or diagnostic events, which are tested in that
// package. This suite covers the prompt written here and the parser that reads
// the reply.
type live struct {
	provider llm.Backend
	latency  time.Duration
	calls    int
	// last is the provider's most recent reply, kept to show an answer that
	// could not be read.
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

				// Unanswered is reported apart from the wrong facts, because an
				// unusable reply and a wrong choice are fixed in different
				// places.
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
				// The role looks values up, so a key must never carry one.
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
