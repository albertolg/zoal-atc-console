package llmtest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

// pointAt has the environment name a provider, as make test-model does.
func pointAt(t *testing.T, provider, url, model string) {
	t.Helper()
	t.Setenv("ZOAL_ATC_LLM_PROVIDER", provider)
	t.Setenv("ZOAL_ATC_LLM_URL", url)
	t.Setenv("ZOAL_ATC_LLM_MODEL", model)
}

// ollama is a server with one model installed, which answers everything alike.
func ollama(t *testing.T, model, answer string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": model}}})
		case "/api/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": model, "response": answer, "done": true, "done_reason": "stop",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestTheEnvironmentChoosesTheProviderAndOnlyOllamaIsGivenAModel(t *testing.T) {
	for _, one := range []struct {
		name, provider, model, wantProvider, wantModel string
	}{
		{"nothing named is Ollama on the measured model", "", "", llm.ProviderOllama, llm.DefaultOllamaModel},
		{"a model named is the one asked", llm.ProviderOllama, " judge ", llm.ProviderOllama, "judge"},
		{"a CLI given no model keeps its own default", llm.ProviderCodex, "", llm.ProviderCodex, ""},
		{"a CLI given a model is asked for it", llm.ProviderCopilot, "big", llm.ProviderCopilot, "big"},
	} {
		t.Run(one.name, func(t *testing.T) {
			pointAt(t, one.provider, "http://model.test", one.model)
			cfg := Config()
			assert.Equal(t, llm.BackendConfig{
				Provider: one.wantProvider, URL: "http://model.test", Model: one.wantModel,
			}, cfg)
		})
	}
}

func TestACorpusIsHeardByTheModelTheEnvironmentNames(t *testing.T) {
	url := ollama(t, "judge", `{"intent":"check_in"}`)
	pointAt(t, llm.ProviderOllama, url, "judge")
	_, name := OpenJudge(t, time.Minute)
	assert.Equal(t, "ollama judge at "+url, name)

	var read []string
	corpus := Corpus[*Utterance]{
		Passes: 1, TurnObserved: "seat.turn",
		Utterances: []*Utterance{{Name: "check in", Says: "with you", Want: "check_in"}},
		Hear: func(t *testing.T, judge *Judge, said *Utterance) Heard {
			response, err := judge.Invoke(t.Context(), contract.ModelRequest{Task: contract.ModelTaskJudge, Prompt: said.Says})
			require.NoError(t, err)
			read = append(read, response.Text)
			var answer struct{ Intent string }
			require.NoError(t, json.Unmarshal([]byte(response.Text), &answer))
			return Heard{Intent: answer.Intent}
		},
	}
	corpus.Run(t)
	assert.Equal(t, []string{`{"intent":"check_in"}`}, read)
}

// failing is a test that records why it was ended.
type failing struct {
	testing.TB
	said string
}

func (*failing) Helper() {}

func (f *failing) Fatalf(format string, args ...any) {
	f.said = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// Somebody asked for this suite by name, so a model that is not there is a
// failure to be told about and never a quiet pass.
func TestAModelThatIsNotThereFailsTheSuiteThatAskedForIt(t *testing.T) {
	pointAt(t, llm.ProviderOllama, ollama(t, "other", "{}"), "required")
	suite := &failing{}
	opened := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		Open(suite, time.Minute)
		opened = true
	}()
	<-done
	assert.False(t, opened, "the suite went on without its model")
	assert.Contains(t, suite.said, `"required" is not installed`)
	assert.Contains(t, suite.said, "ZOAL_ATC_LLM_MODEL", "and says what to set")
}

// silent never answers: a call to it ends when its context does.
type silent struct{ llm.Backend }

func (*silent) Generate(ctx context.Context, _ contract.ModelTask, _ string) (llm.ProviderResult, error) {
	<-ctx.Done()
	return llm.ProviderResult{}, ctx.Err()
}

func (*silent) Chat(ctx context.Context, _ contract.ModelTask, _ contract.ModelConversation) (llm.ProviderResult, error) {
	<-ctx.Done()
	return llm.ProviderResult{}, ctx.Err()
}

func TestACallThatOutlastsItsSuitesLimitIsEnded(t *testing.T) {
	t.Parallel()
	provider := &bounded{&silent{}, time.Millisecond}
	_, err := provider.Generate(t.Context(), contract.ModelTaskJudge, "heard")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	_, err = provider.Chat(t.Context(), contract.ModelTaskAnswer, contract.ModelConversation{})
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestAJudgeAskedNothingHasNoAverage(t *testing.T) {
	t.Parallel()
	assert.Zero(t, NewJudge(&silent{}).Average())
}
