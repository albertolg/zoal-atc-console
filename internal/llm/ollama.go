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
	// structured-output request for a safetensors model — "format":"json", a
	// schema, and the OpenAI endpoint's response_format alike — where older
	// releases ignored the field. Learned from the refusal rather than
	// configured, because the same model name can move between runners.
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

// decoding is how one task is asked. It is per task because the tasks are not
// alike: a judge is a short bounded classification and an answer is the one
// question in this console worth reasoning about.
type decoding struct {
	// think admits hidden reasoning. False everywhere but the answer task, and
	// explicitly rather than by omission: a reasoning model given a bounded
	// judge budget spends it on reasoning and leaves no JSON behind, which is
	// how a mayday stopped being answered once before.
	think bool
	// predict bounds the completion, and with it the latency, since a
	// reasoning model stops when it runs out of tokens rather than when it
	// runs out of thoughts. Zero leaves the provider's own default; unbounded
	// asks for no limit and leaves the caller's deadline to stop it.
	predict int
	// json asks for a JSON object rather than prose.
	json bool
}

// decodings names how each task is decoded.
//
// Only the tasks that were already decoded deliberately appear. A task absent
// from this table is sent as it always was — no format, no options, reasoning
// off — because changing how an existing task is decoded changes what it
// answers, and that is its own evidence rather than a side effect of adding a
// new one.
var decodings = map[contract.ModelTask]decoding{
	contract.ModelTaskJudge: {think: false, predict: 256, json: true},
	// The sector question is a judgement about published names rather than
	// about a pilot, and it is decoded like one for a reason that is about
	// latency: it is asked while a controller is composing a transmission, so
	// it must never think.
	contract.ModelTaskSector: {think: false, predict: 128, json: true},
	// The answer task is the exception this table exists for: it is given no
	// budget at all, and the deadline its role sets is the only bound on it.
	//
	// It used to have one. 2048 truncated roughly one corpus call in fifteen;
	// 4096 covered the longest reasoning then measured (2,905 tokens) and ran
	// the corpus clean, at a 47s mean against 26s, because a reasoning model
	// spends the budget it is given. Then a question nothing on the position's
	// sheet could answer — "which runway are we expecting today?" — ran out of
	// it at 118 seconds, and a pilot who had been stood by was asked to say
	// their request.
	//
	// These are arbitrary questions, which is the whole of what makes them this
	// task. A budget sized to the questions already measured is a limit on the
	// ones nobody has asked yet, and running out of it is the failure that looks
	// identical to a provider that is down. So the model reasons until it
	// answers or the role's deadline cancels it, and the deadline is where the
	// latency is bounded: in the role that knows a pilot is waiting.
	contract.ModelTaskAnswer: {think: true, predict: unbounded, json: true},
	// The explanation comes after the answer, to a pilot who has already
	// waited out one reasoning call, and it chooses one key from a handful.
	// It is a judgement and is decoded as one.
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
	// constraint, and not asked with it again. Every caller already parses the
	// object out of whatever text comes back and turns anything it cannot read
	// into its own safe outcome, which is what it did when older releases
	// ignored the field for the same model.
	// The refusal is recognised by its message and not its status, because
	// the status is not stable: /v1 sends it as 400 and /api/generate as 501.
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
		// DoneReason is why the provider stopped. Anything but "stop" means it
		// did not finish, and the one that matters is "length": a reasoning
		// model that spends its whole budget thinking returns an empty
		// response, and reporting that as an empty completion says the model
		// had nothing to say when in fact it never got to the saying. The
		// caller's safe outcome is the same either way; the log should be
		// honest about which happened.
		DoneReason string `json:"done_reason"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return ProviderResult{}, fmt.Errorf("model ollama: decode response: %w", err)
	}
	if strings.TrimSpace(decoded.Error) != "" {
		return ProviderResult{}, fmt.Errorf("model ollama: %s", decoded.Error)
	}
	// Empty is checked before the reason, so an older provider that sends no
	// done_reason at all still refuses an empty completion the way it did.
	if strings.TrimSpace(decoded.Response) == "" {
		if reason := strings.TrimSpace(decoded.DoneReason); reason != "" && reason != "stop" {
			return ProviderResult{}, fmt.Errorf(
				"model ollama: no completion, provider stopped with %q", reason)
		}
		return ProviderResult{}, fmt.Errorf("model ollama: empty completion")
	}
	// A non-empty completion is returned whatever the provider stopped for, and
	// that is a correction rather than leniency. The judge has always run to a
	// 256-token bound, so a reply that fills it and carries a complete object
	// in front of the truncation has always parsed — and refusing it here on
	// done_reason alone turned readable judgements into "say again" against
	// the real model. Whether what arrived can be read is the caller's parser's
	// question, and every one of them already answers it safely.
	model := strings.TrimSpace(decoded.Model)
	if model == "" {
		model = o.model
	}
	return ProviderResult{Text: decoded.Response, Raw: string(raw), Model: model}, nil
}

// Chat is one turn of a conversation with tools, on /api/chat.
//
// The assistant turns it is handed carry their thinking, and the reasoning it
// returns is handed back the same way: measured, a loop that dropped it between
// rounds made the same call six times and twice stopped with nothing to say.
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
