package llm_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

func TestOllamaChecksInstalledModelAndRequestsStrictJSON(t *testing.T) {
	var generate map[string]any
	generateCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "judge:latest"}}})
		case "/api/generate":
			generateCalls++
			require.Equal(t, http.MethodPost, r.Method)
			require.NoError(t, json.NewDecoder(r.Body).Decode(&generate))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "judge:latest", "response": `{"intent":"radio_check"}`, "done": true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "judge"})
	require.NoError(t, err)
	require.NoError(t, provider.Ready(context.Background()))
	result, err := provider.Generate(context.Background(), contract.ModelTaskJudge, "classify this")
	require.NoError(t, err)
	assert.Equal(t, `{"intent":"radio_check"}`, result.Text)
	assert.Equal(t, "judge:latest", result.Model)
	assert.Equal(t, "judge", generate["model"])
	assert.Equal(t, "classify this", generate["prompt"])
	assert.Equal(t, false, generate["stream"])
	assert.Equal(t, "json", generate["format"])
	assert.Equal(t, false, generate["think"])
	assert.Equal(t, "30m", generate["keep_alive"])
	assert.Equal(t, float64(0), generate["options"].(map[string]any)["temperature"])
	assert.Equal(t, 2, generateCalls, "readiness warms the model before the first real turn")
}

// Ollama's MLX runner cannot constrain decoding and refuses "format" outright
// for a safetensors model, where earlier releases ignored it. The adapter asks
// again unconstrained and stops asking for JSON it cannot have.
func TestOllamaFallsBackWhenStructuredOutputIsUnavailable(t *testing.T) {
	var formats []any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "qwen4:35b-a3b-q4_K_M"}}})
		case "/api/generate":
			var sent map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			formats = append(formats, sent["format"])
			if sent["format"] != nil {
				// What Ollama 0.34 actually sends from /api/generate.
				w.WriteHeader(http.StatusNotImplemented)
				_, _ = w.Write([]byte(`{"error":"structured output is unavailable"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "qwen4:35b-a3b-q4_K_M", "response": `{"intent":"unknown"}`, "done": true, "done_reason": "stop",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "qwen4:35b-a3b-q4_K_M"})
	require.NoError(t, err)
	require.NoError(t, provider.Ready(context.Background()))
	result, err := provider.Generate(context.Background(), contract.ModelTaskJudge, "classify this")
	require.NoError(t, err)
	assert.Equal(t, `{"intent":"unknown"}`, result.Text)
	assert.Equal(t, []any{"json", nil, nil}, formats,
		"refused once, then asked unconstrained from then on")
}

func TestOllamaReadinessFailsWhenConfiguredModelIsMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "other:latest"}}})
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "required"})
	require.NoError(t, err)
	assert.ErrorContains(t, provider.Ready(context.Background()), `required model "required" is not installed`)
}

func TestOllamaRejectsProviderErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "model failed", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "judge"})
	require.NoError(t, err)
	assert.ErrorContains(t, func() error {
		_, err := provider.Generate(context.Background(), contract.ModelTaskJudge, "hello")
		return err
	}(), "500 Internal Server Error")
}

// The answer task is the only one asked to reason, and the only one given no
// budget at all. Both are asserted against the payload rather than
// described, because the judge losing its `think:false` is how a mayday stopped
// being answered once already.
func TestOllamaLetsOnlyTheAnswerTaskThink(t *testing.T) {
	for _, one := range []struct {
		task    contract.ModelTask
		think   bool
		predict any
		format  any
	}{
		{contract.ModelTaskJudge, false, float64(256), "json"},
		// No budget: the role's deadline is the only bound on an answer.
		{contract.ModelTaskAnswer, true, float64(-1), "json"},
		// Untouched by the table, so sent the way it always was: no format and
		// no options at all, and reasoning still off.
		{contract.ModelTaskReadback, false, nil, nil},
	} {
		t.Run(string(one.task), func(t *testing.T) {
			var sent map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
				_ = json.NewEncoder(w).Encode(map[string]any{
					"model": "m", "response": `{"ok":true}`, "done": true, "done_reason": "stop",
				})
			}))
			t.Cleanup(server.Close)

			provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "m"})
			require.NoError(t, err)
			_, err = provider.Generate(context.Background(), one.task, "ask")
			require.NoError(t, err)

			assert.Equal(t, one.think, sent["think"], "reasoning is set explicitly for every task")
			assert.Equal(t, one.format, sent["format"])
			if one.predict == nil {
				assert.NotContains(t, sent, "options")
				return
			}
			options, ok := sent["options"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, one.predict, options["num_predict"])
		})
	}
}

// A reasoning model that spends its whole budget thinking answers nothing, and
// the provider says so in done_reason. Refusing it by that name matters because
// the caller's outcome is a pilot being asked to say their request, and the log
// is the only place that can say whether the model had nothing to say or never
// got to the saying.
func TestOllamaRefusesACompletionTheProviderDidNotFinish(t *testing.T) {
	for _, one := range []struct {
		name     string
		response string
		want     string
	}{
		{"thought until the budget ran out", "", `no completion, provider stopped with "length"`},
	} {
		t.Run(one.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"model": "m", "response": one.response, "done": true, "done_reason": "length",
				})
			}))
			t.Cleanup(server.Close)
			provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "m"})
			require.NoError(t, err)
			_, err = provider.Generate(context.Background(), contract.ModelTaskAnswer, "ask")
			assert.ErrorContains(t, err, one.want)
		})
	}
}

// A provider that sends no done_reason is not a provider that failed. The empty
// completion it used to refuse is still refused, by the same words.
func TestOllamaStillRefusesAnEmptyCompletionWithoutADoneReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "m", "response": "", "done": true})
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "m"})
	require.NoError(t, err)
	_, err = provider.Generate(context.Background(), contract.ModelTaskAnswer, "ask")
	assert.ErrorContains(t, err, "empty completion")
}

// Reasoning arrives in a field of its own and must never reach a parser. It is
// kept for the rotating DEBUG log, which is what Raw is, and Text is the
// response alone.
func TestOllamaKeepsReasoningOutOfTheCompletionText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m", "done": true, "done_reason": "stop",
			"thinking": "the pilot said handoff, which is the assigned level and not the transition",
			"response": `{"facts":["cleared_altitude_ft"]}`,
		})
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "m"})
	require.NoError(t, err)
	result, err := provider.Generate(context.Background(), contract.ModelTaskAnswer, "ask")
	require.NoError(t, err)
	assert.Equal(t, `{"facts":["cleared_altitude_ft"]}`, result.Text)
	assert.NotContains(t, result.Text, "transition")
	assert.Contains(t, result.Raw, "the pilot said handoff", "the reasoning is kept for the debug log")
}

// A truncated completion that carries something is still returned, and this is
// the case that says why. The judge has always run to a 256-token bound, so a
// reply that fills it with a complete object in front of the truncation has
// always parsed; refusing it on done_reason alone turned readable judgements
// into "say again" against the real model. What arrived is the caller's
// parser's problem, and every parser here already fails safely.
func TestOllamaReturnsATruncatedCompletionThatCarriesSomething(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m", "done": true, "done_reason": "length",
			"response": `{"intent":"radio_check","confidence":0.94,"slots":{}} and then it ran ou`,
		})
	}))
	t.Cleanup(server.Close)
	provider, err := llm.NewOllama(llm.OllamaConfig{URL: server.URL, Model: "m"})
	require.NoError(t, err)
	result, err := provider.Generate(context.Background(), contract.ModelTaskJudge, "classify")
	require.NoError(t, err)
	assert.Contains(t, result.Text, `"intent":"radio_check"`)
}
