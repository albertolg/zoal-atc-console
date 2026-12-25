package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const maxOllamaResponseBytes = 4 << 20

type OllamaConfig struct {
	URL       string
	Model     string
	KeepAlive string
	Client    *http.Client
}

// Ollama is the local Ollama HTTP adapter. Deadlines are supplied by Service,
// so the same configured bound covers connection, inference and response read.
type Ollama struct {
	base      *url.URL
	model     string
	keepAlive string
	client    *http.Client
	// unconstrained records that the provider cannot constrain this model's
	// output. Ollama's MLX runner has no grammar sampler, so it refuses every
	// structured-output request for a safetensors model: "format":"json", a
	// schema, and the OpenAI endpoint's response_format alike. Learned from the
	// refusal rather than configured, because the same model name can move
	// between runners.
	unconstrained atomic.Bool
}

// unbounded is Ollama's num_predict for "generate until done".
const unbounded = -1

// readinessPrompt is the question a provider answers before a pilot asks one.
const readinessPrompt = `Return exactly {"intent":"unknown","confidence":1,"slots":{}} and nothing else.`

// structuredOutputUnavailable is the refusal Ollama gives when the runner
// serving a model cannot constrain decoding.
const structuredOutputUnavailable = "structured output is unavailable"

func NewOllama(cfg OllamaConfig) (*Ollama, error) {
	base, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("model ollama: valid base URL is required")
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("model ollama: unsupported URL scheme %q", base.Scheme)
	}
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("model ollama: base URL cannot contain a query or fragment")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, fmt.Errorf("model ollama: model name is required")
	}
	client := cfg.Client
	if client == nil {
		client = http.DefaultClient
	}
	keepAlive := strings.TrimSpace(cfg.KeepAlive)
	if keepAlive == "" {
		keepAlive = "30m"
	}
	return &Ollama{base: base, model: model, keepAlive: keepAlive, client: client}, nil
}

func (*Ollama) Name() string { return "ollama" }

func (o *Ollama) Ready(ctx context.Context) error {
	endpoint := o.endpoint("/api/tags")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("model ollama: readiness request: %w", err)
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return fmt.Errorf("model ollama: reach %s: %w", endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("model ollama: readiness returned %s", resp.Status)
	}
	var tags struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := decodeLimited(resp.Body, &tags); err != nil {
		return fmt.Errorf("model ollama: decode readiness: %w", err)
	}
	for _, installed := range tags.Models {
		if modelNameMatches(o.model, installed.Name) || modelNameMatches(o.model, installed.Model) {
			if _, err := o.Generate(ctx, contract.ModelTaskJudge, readinessPrompt); err != nil {
				return fmt.Errorf("model ollama: warm required model %q: %w", o.model, err)
			}
			return nil
		}
	}
	return fmt.Errorf("model ollama: required model %q is not installed", o.model)
}

// Load loads the model, or keeps a loaded one for another keep-alive: Ollama
// answers a request with no prompt that way and generates nothing.
func (o *Ollama) Load(ctx context.Context) error {
	raw, status, err := o.post(ctx, "/api/generate", map[string]any{
		"model": o.model, "stream": false, "keep_alive": o.keepAlive,
	})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("model ollama: load returned %d %s: %s",
			status, http.StatusText(status), strings.TrimSpace(string(raw)))
	}
	return nil
}

// decoding is how one task is asked: a judge is a short bounded classification,
// and an answer needs reasoning.
type decoding struct {
	// think admits hidden reasoning. It is always sent explicitly: a reasoning
	// model given a bounded budget spends it on reasoning and returns no JSON.
	think bool
	// predict bounds the completion, and with it the latency. Zero leaves the
	// provider's own default; unbounded asks for no limit and leaves the
	// caller's deadline to stop it.
	predict int
	// json asks for a JSON object rather than prose.
	json bool
}

// decodings names how each task is decoded. A task absent from this table is
// sent with no format, no options and reasoning off. Changing how a task is
// decoded changes what it answers, so an entry needs its own evidence.
var decodings = map[contract.ModelTask]decoding{
	contract.ModelTaskJudge: {think: false, predict: 256, json: true},
	// The sector question is asked while a controller is composing a
	// transmission, so it must not spend time reasoning.
	contract.ModelTaskSector: {think: false, predict: 128, json: true},
	// Pilots' questions are arbitrary, so no token budget fits them all, and a
	// model that runs out of one while reasoning returns nothing. The deadline
	// the role sets is the only bound.
	contract.ModelTaskAnswer: {think: true, predict: unbounded, json: true},
	// The explanation follows an answer the pilot has already waited for, and
	// only chooses one key from a handful, so it is decoded as a judgement.
	contract.ModelTaskExplain: {think: false, predict: 256, json: true},
	// The open tier reasons over tool results, unbounded like the answer, and
	// writes a sentence rather than an object, so no format is forced: a JSON
	// constraint on a turn that should be a tool call suppresses the call.
	contract.ModelTaskLookup: {think: true, predict: unbounded},
}

func (o *Ollama) Generate(ctx context.Context, task contract.ModelTask, prompt string) (ProviderResult, error) {
	how := decodings[task]
	payload := map[string]any{
		"model": o.model, "prompt": prompt, "stream": false,
		"keep_alive": o.keepAlive,
		"think":      how.think,
	}
	constrained := how.json && !o.unconstrained.Load()
	if constrained {
		payload["format"] = "json"
	}
	if how.predict != 0 {
		payload["options"] = map[string]any{
			"temperature": 0, "top_p": 0.9, "top_k": 40,
			"num_predict": how.predict, "seed": 1234,
		}
	}
	raw, status, err := o.post(ctx, "/api/generate", payload)
	if err != nil {
		return ProviderResult{}, err
	}
	// A runner that cannot constrain output is asked again without the
	// constraint, and not asked with it again. This is safe because every
	// caller parses the object out of whatever text comes back and turns
	// anything it cannot read into its own safe outcome. The refusal is
	// recognised by its message because its status varies: /v1 sends it as 400
	// and /api/generate as 501.
	if constrained && (status < 200 || status >= 300) &&
		strings.Contains(string(raw), structuredOutputUnavailable) {
		o.unconstrained.Store(true)
		delete(payload, "format")
		if raw, status, err = o.post(ctx, "/api/generate", payload); err != nil {
			return ProviderResult{}, err
		}
	}
	if status < 200 || status >= 300 {
		return ProviderResult{}, fmt.Errorf("model ollama: generate returned %d %s: %s",
			status, http.StatusText(status), strings.TrimSpace(string(raw)))
	}
	var decoded struct {
		Model    string `json:"model"`
		Response string `json:"response"`
		Error    string `json:"error"`
		// DoneReason is why the provider stopped; anything but "stop" means it
		// did not finish. "length" with an empty response is a reasoning model
		// that spent its whole budget thinking, which the log must tell apart
		// from a model that had nothing to say.
		DoneReason string `json:"done_reason"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return ProviderResult{}, fmt.Errorf("model ollama: decode response: %w", err)
	}
	if strings.TrimSpace(decoded.Error) != "" {
		return ProviderResult{}, fmt.Errorf("model ollama: %s", decoded.Error)
	}
	// Empty is checked before the reason, so a provider that sends no
	// done_reason still has an empty completion refused.
	if strings.TrimSpace(decoded.Response) == "" {
		if reason := strings.TrimSpace(decoded.DoneReason); reason != "" && reason != "stop" {
			return ProviderResult{}, fmt.Errorf(
				"model ollama: no completion, provider stopped with %q", reason)
		}
		return ProviderResult{}, fmt.Errorf("model ollama: empty completion")
	}
	// A non-empty completion is returned whatever the provider stopped for: a
	// truncated reply may still carry a complete object, and every caller's
	// parser already handles one that does not.
	model := strings.TrimSpace(decoded.Model)
	if model == "" {
		model = o.model
	}
	return ProviderResult{Text: decoded.Response, Raw: string(raw), Model: model}, nil
}

// Chat is one turn of a conversation with tools, on /api/chat.
//
// The reasoning it returns must be handed back with the assistant's turn: a
// model that loses it between rounds repeats the same tool calls or stops with
// nothing to say.
func (o *Ollama) Chat(ctx context.Context, task contract.ModelTask, conversation contract.ModelConversation) (ProviderResult, error) {
	how := decodings[task]
	tools := make([]map[string]any, 0, len(conversation.Tools))
	for _, tool := range conversation.Tools {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": tool.Name, "description": tool.Description, "parameters": tool.Parameters,
		}})
	}
	messages := make([]map[string]any, 0, len(conversation.Messages))
	for _, message := range conversation.Messages {
		entry := map[string]any{"role": message.Role, "content": message.Content}
		if message.Thinking != "" {
			entry["thinking"] = message.Thinking
		}
		if message.ToolName != "" {
			entry["tool_name"] = message.ToolName
		}
		if len(message.ToolCalls) > 0 {
			calls := make([]map[string]any, 0, len(message.ToolCalls))
			for _, call := range message.ToolCalls {
				calls = append(calls, map[string]any{"function": map[string]any{
					"name": call.Name, "arguments": call.Arguments,
				}})
			}
			entry["tool_calls"] = calls
		}
		messages = append(messages, entry)
	}
	payload := map[string]any{
		"model": o.model, "messages": messages, "stream": false,
		"keep_alive": o.keepAlive, "think": how.think,
		"options": map[string]any{"temperature": 0, "top_p": 0.9, "top_k": 40,
			"num_predict": how.predict, "seed": 1234},
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	raw, status, err := o.post(ctx, "/api/chat", payload)
	if err != nil {
		return ProviderResult{}, err
	}
	if status < 200 || status >= 300 {
		return ProviderResult{}, fmt.Errorf("model ollama: chat returned %d %s: %s",
			status, http.StatusText(status), strings.TrimSpace(string(raw)))
	}
	var decoded struct {
		Model   string `json:"model"`
		Error   string `json:"error"`
		Message struct {
			Content   string `json:"content"`
			Thinking  string `json:"thinking"`
			ToolCalls []struct {
				Function struct {
					Name      string         `json:"name"`
					Arguments map[string]any `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		DoneReason string `json:"done_reason"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return ProviderResult{}, fmt.Errorf("model ollama: decode chat: %w", err)
	}
	if strings.TrimSpace(decoded.Error) != "" {
		return ProviderResult{}, fmt.Errorf("model ollama: %s", decoded.Error)
	}
	result := ProviderResult{Text: decoded.Message.Content, Raw: string(raw),
		Model: strings.TrimSpace(decoded.Model), Thinking: decoded.Message.Thinking}
	if result.Model == "" {
		result.Model = o.model
	}
	for _, call := range decoded.Message.ToolCalls {
		result.ToolCalls = append(result.ToolCalls, contract.ModelToolCall{
			Name: call.Function.Name, Arguments: call.Function.Arguments})
	}
	if strings.TrimSpace(result.Text) == "" && len(result.ToolCalls) == 0 {
		if reason := strings.TrimSpace(decoded.DoneReason); reason != "" && reason != "stop" {
			return ProviderResult{}, fmt.Errorf("model ollama: no turn, provider stopped with %q", reason)
		}
		return ProviderResult{}, fmt.Errorf("model ollama: empty turn")
	}
	return result, nil
}

// post sends one request and returns the bounded body and status.
func (o *Ollama) post(ctx context.Context, path string, payload map[string]any) ([]byte, int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, fmt.Errorf("model ollama: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint(path), bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("model ollama: generate request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("model ollama: generate: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponseBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("model ollama: read response: %w", err)
	}
	if len(raw) > maxOllamaResponseBytes {
		return nil, 0, fmt.Errorf("model ollama: response exceeds %d bytes", maxOllamaResponseBytes)
	}
	return raw, resp.StatusCode, nil
}

func (o *Ollama) endpoint(path string) string {
	base := *o.base
	base.Path = strings.TrimRight(base.Path, "/") + path
	base.RawQuery = ""
	base.Fragment = ""
	return base.String()
}

func modelNameMatches(want, candidate string) bool {
	want, candidate = strings.TrimSpace(want), strings.TrimSpace(candidate)
	if strings.EqualFold(want, candidate) {
		return true
	}
	return !strings.Contains(want, ":") && strings.HasPrefix(strings.ToLower(candidate), strings.ToLower(want)+":")
}

func decodeLimited(reader io.Reader, target any) error {
	limited := io.LimitReader(reader, maxOllamaResponseBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	if len(data) > maxOllamaResponseBytes {
		return fmt.Errorf("response exceeds %d bytes", maxOllamaResponseBytes)
	}
	return json.Unmarshal(data, target)
}
