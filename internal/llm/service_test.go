package llm_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

type fakeProvider struct {
	mu       sync.Mutex
	calls    int
	generate func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error)
}

func (*fakeProvider) Name() string                  { return "test-provider" }
func (*fakeProvider) Ready(_ context.Context) error { return nil }
func (p *fakeProvider) Calls() int                  { p.mu.Lock(); defer p.mu.Unlock(); return p.calls }
func (p *fakeProvider) Generate(ctx context.Context, task contract.ModelTask, prompt string) (llm.ProviderResult, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	return p.generate(ctx, task, prompt)
}

type memoryCache struct {
	mu      sync.Mutex
	results map[string]contract.ModelResponse
}

func (c *memoryCache) Load(_ context.Context, key string) (contract.ModelResponse, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	response, ok := c.results[key]
	return response, ok, nil
}

func (c *memoryCache) SaveIfAbsent(_ context.Context, key string, response contract.ModelResponse) (contract.ModelResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if canonical, ok := c.results[key]; ok {
		return canonical, nil
	}
	c.results[key] = response
	return response, nil
}

type recordingStream struct {
	mu        sync.Mutex
	envelopes []event.Envelope
}

func (*recordingStream) EnsureGroup(context.Context, string, string) error { return nil }
func (s *recordingStream) Publish(_ context.Context, _ string, envelope event.Envelope) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.envelopes = append(s.envelopes, envelope)
	return "1-0", nil
}
func (*recordingStream) ReadNew(context.Context, string, string, string, int64, time.Duration) ([]event.Delivery, error) {
	return nil, nil
}
func (*recordingStream) ClaimStale(context.Context, string, string, string, time.Duration, int64) ([]event.Delivery, error) {
	return nil, nil
}
func (*recordingStream) Ack(context.Context, string, string, ...string) error { return nil }

func modelRequest(prompt string) contract.ModelRequest {
	return contract.ModelRequest{
		ID: "turn-1:ground:judge:0", Role: contract.RoleGround,
		Task: contract.ModelTaskJudge, PromptVersion: "ground-v1",
		Prompt: prompt, Transcript: "scratchy radio check",
	}
}

func TestServiceRecoversCanonicalCompletionWithoutCallingProviderAgain(t *testing.T) {
	provider := &fakeProvider{generate: func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error) {
		return llm.ProviderResult{Text: `{"intent":"radio_check"}`, Model: "fixed"}, nil
	}}
	cache := &memoryCache{results: map[string]contract.ModelResponse{}}
	flow := &recordingStream{}
	service, err := llm.NewService(provider, cache, flow, llm.ServiceConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	first, err := service.Invoke(context.Background(), modelRequest("prompt one"))
	require.NoError(t, err)
	second, err := service.Invoke(context.Background(), modelRequest("prompt one"))
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, 1, provider.Calls())
	require.Len(t, flow.envelopes, 2)
	assert.Equal(t, event.TypeModelCompleted, flow.envelopes[0].Type)
	assert.Equal(t, event.TypeModelCompleted, flow.envelopes[1].Type)
	assert.NotContains(t, string(flow.envelopes[0].Payload), "prompt one")
	assert.NotContains(t, string(flow.envelopes[0].Payload), "scratchy radio check")
}

func TestServiceFingerprintChangesWithPrompt(t *testing.T) {
	provider := &fakeProvider{generate: func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error) {
		return llm.ProviderResult{Text: `{"intent":"unknown"}`, Model: "fixed"}, nil
	}}
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, nil,
		llm.ServiceConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	_, err = service.Invoke(context.Background(), modelRequest("state version zero"))
	require.NoError(t, err)
	_, err = service.Invoke(context.Background(), modelRequest("state version one"))
	require.NoError(t, err)
	assert.Equal(t, 2, provider.Calls())
}

func TestServiceBoundsProviderCallAndPublishesFailure(t *testing.T) {
	provider := &fakeProvider{generate: func(ctx context.Context, _ contract.ModelTask, _ string) (llm.ProviderResult, error) {
		<-ctx.Done()
		return llm.ProviderResult{}, ctx.Err()
	}}
	flow := &recordingStream{}
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, flow,
		llm.ServiceConfig{Timeout: 10 * time.Millisecond}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	_, err = service.Invoke(context.Background(), modelRequest("slow prompt"))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, flow.envelopes, 1)
	assert.Equal(t, event.TypeModelFailed, flow.envelopes[0].Type)
}

func TestServiceRejectsInvalidProviderCompletionBeforeCaching(t *testing.T) {
	provider := &fakeProvider{generate: func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error) {
		return llm.ProviderResult{}, fmt.Errorf("boom")
	}}
	cache := &memoryCache{results: map[string]contract.ModelResponse{}}
	service, err := llm.NewService(provider, cache, nil, llm.ServiceConfig{}, slog.Default())
	require.NoError(t, err)
	_, err = service.Invoke(context.Background(), modelRequest("prompt"))
	assert.ErrorContains(t, err, "boom")
	assert.Empty(t, cache.results)
}

func TestServiceWritesFullModelEvidenceAtDebugLevel(t *testing.T) {
	provider := &fakeProvider{generate: func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error) {
		return llm.ProviderResult{
			Text: `{"intent":"radio_check"}`, Raw: `{"response":"raw-provider-evidence"}`, Model: "fixed",
		}, nil
	}}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, nil,
		llm.ServiceConfig{}, logger)
	require.NoError(t, err)
	request := modelRequest("full-role-prompt-evidence")
	request.Transcript = "full-transcript-evidence"
	_, err = service.Invoke(context.Background(), request)
	require.NoError(t, err)
	assert.Contains(t, output.String(), "full-role-prompt-evidence")
	assert.Contains(t, output.String(), "full-transcript-evidence")
	assert.Contains(t, output.String(), "raw-provider-evidence")
}

// The model is the one thing several pilots share. Left unbounded, a busy
// frequency turns into every pilot waiting for every other pilot.
func TestNoMoreCallsReachTheProviderAtOnceThanItWasGiven(t *testing.T) {
	var inFlight, peak atomic.Int64
	release := make(chan struct{})
	provider := &fakeProvider{generate: func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error) {
		current := inFlight.Add(1)
		for {
			high := peak.Load()
			if current <= high || peak.CompareAndSwap(high, current) {
				break
			}
		}
		<-release
		inFlight.Add(-1)
		return llm.ProviderResult{Text: `{"ok":true}`}, nil
	}}
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, nil,
		llm.ServiceConfig{Timeout: 5 * time.Second, Concurrent: 2}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = service.Invoke(context.Background(), contract.ModelRequest{
				ID: fmt.Sprintf("turn-%d", i), Role: contract.RoleGround,
				Task: contract.ModelTaskJudge, PromptVersion: "v1",
				Prompt: fmt.Sprintf("judge %d", i),
			})
		}(i)
	}
	require.Eventually(t, func() bool { return inFlight.Load() == 2 }, 2*time.Second, 5*time.Millisecond)
	close(release)
	wg.Wait()

	assert.LessOrEqual(t, peak.Load(), int64(2),
		"the provider was given more turns at once than the console has capacity for")
}

// A turn that spends its whole budget queueing has taken as long as one that
// spent it being answered, and the pilot is owed the same safe outcome.
func TestATurnThatCannotGetThroughInTimeFailsRatherThanWaits(t *testing.T) {
	holding := make(chan struct{})
	started := make(chan struct{}, 1)
	provider := &fakeProvider{generate: func(context.Context, contract.ModelTask, string) (llm.ProviderResult, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-holding
		return llm.ProviderResult{Text: `{"ok":true}`}, nil
	}}
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, nil,
		llm.ServiceConfig{Timeout: 100 * time.Millisecond, Concurrent: 1}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	go func() {
		_, _ = service.Invoke(context.Background(), contract.ModelRequest{
			ID: "first", Role: contract.RoleGround, Task: contract.ModelTaskJudge,
			PromptVersion: "v1", Prompt: "the one holding capacity",
		})
	}()
	<-started

	_, err = service.Invoke(context.Background(), contract.ModelRequest{
		ID: "second", Role: contract.RoleTower, Task: contract.ModelTaskJudge,
		PromptVersion: "v1", Prompt: "the one that waits",
	})
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "waited for capacity")
	close(holding)
}

// A judgement has its own short deadline, and the answer that is allowed to
// reason keeps the long one. One judgement that hung for the whole three
// minutes froze Montreal Center with the pilot's next two calls queued behind
// it.
func TestAJudgementGivesUpLongBeforeAnAnswerWould(t *testing.T) {
	deadlines := map[contract.ModelTask]time.Duration{}
	var mu sync.Mutex
	provider := &fakeProvider{generate: func(ctx context.Context, task contract.ModelTask, _ string) (llm.ProviderResult, error) {
		deadline, _ := ctx.Deadline()
		mu.Lock()
		deadlines[task] = time.Until(deadline)
		mu.Unlock()
		if task == contract.ModelTaskAnswer {
			return llm.ProviderResult{}, errors.New("not waiting for this one")
		}
		<-ctx.Done()
		return llm.ProviderResult{}, ctx.Err()
	}}
	service, err := llm.NewService(provider, &memoryCache{results: map[string]contract.ModelResponse{}}, &recordingStream{},
		llm.ServiceConfig{Timeout: time.Hour, QuickTimeout: 20 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	started := time.Now()
	_, err = service.Invoke(context.Background(), modelRequest("hung judgement"))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 5*time.Second, "given up at the short deadline")

	answer := modelRequest("reasoned answer")
	answer.ID, answer.Task = "turn-2:ground:answer:0", contract.ModelTaskAnswer
	_, _ = service.Invoke(context.Background(), answer)
	mu.Lock()
	defer mu.Unlock()
	assert.Greater(t, deadlines[contract.ModelTaskAnswer], 30*time.Minute, "the answer keeps the long deadline")
	assert.Less(t, deadlines[contract.ModelTaskJudge], time.Second)
}
