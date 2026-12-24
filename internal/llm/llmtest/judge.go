package llmtest

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

// Judge is the provider as a controller sees it. Deliberately not the model
// service: the cache, the concurrency bound and the diagnostic events are that
// package's and are tested there. What a suite asking a Judge has under test is
// the prompt its role writes and the parser it reads the answer with.
type Judge struct {
	provider llm.Backend
	latency  time.Duration
	calls    int
	// last and judgement are the provider's own words, kept so an answer this
	// console could not read can be shown rather than described.
	last      string
	judgement string
}

// NewJudge is a provider asked directly, with nothing asked of it yet.
func NewJudge(provider llm.Backend) *Judge { return &Judge{provider: provider} }

// OpenJudge is the configured provider as a Judge, and what to call it in the
// log. It fails the test where Open does.
func OpenJudge(t testing.TB, perCall time.Duration) (judge *Judge, name string) {
	t.Helper()
	provider, name := Open(t, perCall)
	return NewJudge(provider), name
}

// Invoke puts one question to the provider.
func (j *Judge) Invoke(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	started := time.Now()
	result, err := j.provider.Generate(ctx, request.Task, request.Prompt)
	j.latency += time.Since(started)
	j.calls++
	if err != nil {
		return contract.ModelResponse{}, err
	}
	j.last = result.Text
	if request.Task == contract.ModelTaskJudge {
		j.judgement = result.Text
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: result.Text,
		Provider: j.provider.Name(), Model: result.Model, CompletedAt: time.Now().UTC(),
	}, nil
}

// Last is the provider's words for the most recent call, whatever it asked.
func (j *Judge) Last() string { return j.last }

// Judgement is the provider's words for the most recent reading of a pilot's
// transmission, which other questions may have followed.
func (j *Judge) Judgement() string { return j.judgement }

// Spent is how many calls were made and how long they took together.
func (j *Judge) Spent() string {
	return fmt.Sprintf("%d calls, %s total", j.calls, j.latency.Round(time.Millisecond))
}

// Average is how long one call took.
func (j *Judge) Average() time.Duration {
	return (j.latency / time.Duration(max(j.calls, 1))).Round(time.Millisecond)
}

// JudgementIssue is what went wrong reading the transmission, when something
// did, off the event of this kind the role records a pilot's turn with. It
// matters because "heard as unknown" has two completely different causes: a
// model that read the words and could not place them, and a model whose answer
// this console could not parse at all. One is a prompt that needs an example;
// the other is broken JSON, and they are fixed differently.
func JudgementIssue(events []contract.DomainEvent, kind string) string {
	for _, event := range events {
		if event.Kind != kind {
			continue
		}
		var payload struct {
			JudgementIssue string `json:"judgementIssue"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil {
			return payload.JudgementIssue
		}
	}
	return ""
}
