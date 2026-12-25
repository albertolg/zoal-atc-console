package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

const Stream = "model-calls"

type ServiceConfig struct {
	// Timeout bounds the calls allowed to reason, the answer and the lookup,
	// which can take tens of seconds behind a "stand by".
	Timeout time.Duration
	// QuickTimeout bounds every other call, such as the intent judgement, the
	// readback check and the sector reading. A pilot waits on each one with the
	// frequency silent, and a role's worker takes one input at a time, so a
	// hung call also holds up every call behind it. Timed out, a judgement
	// becomes the role's safe "say again".
	QuickTimeout time.Duration
	// Concurrent bounds how many calls reach the provider at once. The model is
	// shared by every pilot and does not scale by adding a console, and past a
	// few requests at a time each one slows down all the others.
	//
	// Waiting is bounded by the same deadline as the call, so a turn that
	// cannot get through in time becomes the controller's own safe outcome.
	Concurrent int
	Now        func() time.Time
}

type Service struct {
	provider Provider
	cache    Cache
	flow     event.Stream
	timeout  time.Duration
	quick    time.Duration
	// capacity is the provider's. Waiting for it ends with the call's own
	// deadline.
	capacity *capacity
	now      func() time.Time
	log      *slog.Logger
}

func NewService(provider Provider, cache Cache, flow event.Stream, cfg ServiceConfig, log *slog.Logger) (*Service, error) {
	if provider == nil || cache == nil {
		return nil, fmt.Errorf("llm: provider and shared completion cache are required")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 6 * time.Minute
	}
	if cfg.QuickTimeout <= 0 {
		cfg.QuickTimeout = DefaultQuickTimeout
	}
	if cfg.QuickTimeout > cfg.Timeout {
		cfg.QuickTimeout = cfg.Timeout
	}
	if cfg.Concurrent <= 0 {
		// With one, the second pilot to speak always waits for the first; with
		// many, the model answers all of them slowly.
		cfg.Concurrent = 2
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		provider: provider, cache: cache, flow: flow,
		timeout: cfg.Timeout, quick: cfg.QuickTimeout, capacity: newCapacity(cfg.Concurrent),
		now: cfg.Now, log: log,
	}, nil
}

// wait holds a call until the provider has room for it: a real pilot's before
// any for an aircraft the console flies (capacity).
func (s *Service) wait(ctx context.Context, request contract.ModelRequest, simulated bool) error {
	queued := s.now()
	if err := s.capacity.acquire(ctx, simulated); err != nil {
		return fmt.Errorf("llm: %s request %s waited for capacity: %w", request.Task, request.ID, err)
	}
	if waited := s.now().Sub(queued); waited >= time.Millisecond {
		s.log.Debug("model call queued",
			"request_id", request.ID, "role", request.Role, "simulated", simulated, "waited", waited)
	}
	return nil
}

// DefaultQuickTimeout is about three times the slowest expected judgement, so a
// slow provider still answers and a hung one costs seconds, not minutes.
const DefaultQuickTimeout = 55 * time.Second

// deadline is how long one task may take, waiting for capacity included.
func (s *Service) deadline(task contract.ModelTask) time.Duration {
	if task == contract.ModelTaskAnswer || task == contract.ModelTaskLookup {
		return s.timeout
	}
	return s.quick
}

func (s *Service) Invoke(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if err := request.Validate(); err != nil {
		return contract.ModelResponse{}, err
	}
	fingerprint, promptHash, err := fingerprint(request)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	if cached, found, err := s.cache.Load(ctx, fingerprint); err != nil {
		return contract.ModelResponse{}, err
	} else if found {
		s.log.Debug("model completion cache hit",
			"request_id", request.ID, "role", request.Role, "task", request.Task,
			"provider", cached.Provider, "model", cached.Model, "prompt_sha256", promptHash,
			"prompt", request.Prompt, "transcript", request.Transcript, "response", cached.Text, "raw", cached.Raw)
		s.publish(ctx, request, cached, fingerprint, true, 0, nil)
		return cached, nil
	}

	// The deadline covers the wait as well as the call, because the pilot waits
	// through both.
	callCtx, cancel := context.WithTimeout(ctx, s.deadline(request.Task))
	defer cancel()
	started := s.now()
	simulated := contract.IsForSimulated(ctx)
	if err := s.wait(callCtx, request, simulated); err != nil {
		s.log.Warn("model call gave up waiting for capacity",
			"request_id", request.ID, "role", request.Role, "error", err)
		s.publish(ctx, request, contract.ModelResponse{}, fingerprint, false, s.now().Sub(started), err)
		return contract.ModelResponse{}, err
	}
	// Waiting for a slot is a different problem from a slow model, and the
	// latency counts both, so the wait is reported beside it.
	waited := max(s.now().Sub(started), 0)
	var result ProviderResult
	var callErr error
	if request.Conversation != nil {
		conversant, ok := s.provider.(Conversant)
		if !ok {
			callErr = fmt.Errorf("provider %s cannot hold a conversation", s.provider.Name())
		} else {
			result, callErr = conversant.Chat(callCtx, request.Task, *request.Conversation)
		}
	} else {
		result, callErr = s.provider.Generate(callCtx, request.Task, request.Prompt)
	}
	s.capacity.release(simulated)
	completed := s.now().UTC()
	latency := max(completed.Sub(started), 0)
	if callErr != nil {
		err = fmt.Errorf("llm: %s %s request %s: %w", s.provider.Name(), request.Task, request.ID, callErr)
		s.log.Warn("model call failed",
			"request_id", request.ID, "role", request.Role, "task", request.Task,
			"provider", s.provider.Name(), "prompt_sha256", promptHash,
			"latency_ms", latency.Milliseconds(), "waited_ms", waited.Milliseconds(), "error", err)
		s.log.Debug("failed model call detail", "request_id", request.ID,
			"prompt", request.Prompt, "transcript", request.Transcript)
		s.publish(ctx, request, contract.ModelResponse{}, fingerprint, false, waited, err)
		return contract.ModelResponse{}, err
	}

	response := contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: result.Text, Raw: result.Raw,
		Provider: s.provider.Name(), Model: result.Model, PromptSHA256: promptHash,
		CompletedAt: completed, LatencyMillis: latency.Milliseconds(),
		ToolCalls: result.ToolCalls, Thinking: result.Thinking,
	}
	if err := response.Validate(); err != nil {
		err = fmt.Errorf("llm: invalid provider response: %w", err)
		s.publish(ctx, request, contract.ModelResponse{}, fingerprint, false, waited, err)
		return contract.ModelResponse{}, err
	}
	canonical, err := s.cache.SaveIfAbsent(ctx, fingerprint, response)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	s.log.Info("model call completed",
		"request_id", request.ID, "role", request.Role, "task", request.Task, "simulated", simulated,
		"provider", canonical.Provider, "model", canonical.Model,
		"prompt_sha256", promptHash, "latency_ms", canonical.LatencyMillis,
		"waited_ms", waited.Milliseconds())
	s.log.Debug("model call detail", "request_id", request.ID,
		"prompt", request.Prompt, "transcript", request.Transcript,
		"response", canonical.Text, "raw", canonical.Raw)
	s.publish(ctx, request, canonical, fingerprint, false, waited, nil)
	return canonical, nil
}

func fingerprint(request contract.ModelRequest) (string, string, error) {
	prompt := sha256.Sum256([]byte(request.Prompt))
	encoded, err := json.Marshal(struct {
		ID            string             `json:"id"`
		Role          contract.Role      `json:"role"`
		Task          contract.ModelTask `json:"task"`
		PromptVersion string             `json:"prompt_version"`
		PromptSHA256  string             `json:"prompt_sha256"`
		Transcript    string             `json:"transcript"`
	}{request.ID, request.Role, request.Task, request.PromptVersion, hex.EncodeToString(prompt[:]), request.Transcript})
	if err != nil {
		return "", "", fmt.Errorf("llm: fingerprint request: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), hex.EncodeToString(prompt[:]), nil
}

type flowPayload struct {
	RequestID     string             `json:"request_id"`
	Role          contract.Role      `json:"role"`
	Task          contract.ModelTask `json:"task"`
	PromptVersion string             `json:"prompt_version"`
	PromptSHA256  string             `json:"prompt_sha256,omitempty"`
	Provider      string             `json:"provider,omitempty"`
	Model         string             `json:"model,omitempty"`
	LatencyMillis int64              `json:"latency_millis,omitempty"`
	// WaitedMillis is the part of the latency spent waiting for a free slot
	// before the provider was asked.
	WaitedMillis   int64  `json:"waited_millis,omitempty"`
	CompletionFrom string `json:"completion_from,omitempty"`
	Error          string `json:"error,omitempty"`
}

func (s *Service) publish(ctx context.Context, request contract.ModelRequest, response contract.ModelResponse, fingerprint string, cacheHit bool, waited time.Duration, cause error) {
	if s.flow == nil {
		return
	}
	eventType := event.TypeModelCompleted
	payload := flowPayload{
		RequestID: request.ID, Role: request.Role, Task: request.Task,
		PromptVersion: request.PromptVersion, PromptSHA256: response.PromptSHA256,
		Provider: response.Provider, Model: response.Model, LatencyMillis: response.LatencyMillis,
		CompletionFrom: "provider", WaitedMillis: waited.Milliseconds(),
	}
	if cacheHit {
		payload.CompletionFrom = "cache"
	}
	if cause != nil {
		eventType = event.TypeModelFailed
		payload.Error = cause.Error()
		payload.CompletionFrom = ""
	}
	if payload.PromptSHA256 == "" {
		prompt := sha256.Sum256([]byte(request.Prompt))
		payload.PromptSHA256 = hex.EncodeToString(prompt[:])
	}
	envelope, err := event.New(request.ID+":"+string(eventType)+":"+fingerprint[:12], eventType, s.now(), payload)
	if err != nil {
		s.log.Debug("model diagnostic event rejected", "request_id", request.ID, "error", err)
		return
	}
	if _, err := s.flow.Publish(ctx, Stream, envelope); err != nil {
		s.log.Debug("model diagnostic event publish failed", "request_id", request.ID, "error", err)
	}
}
