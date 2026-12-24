package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type loads struct {
	count int
	err   error
}

func (l *loads) Load(context.Context) error { l.count++; return l.err }

func TestTheModelIsKeptLoadedOnlyWhileAPilotIsFlying(t *testing.T) {
	model, flying := &loads{}, false
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	warmer, err := NewWarmer(model, PilotsFunc(func(context.Context) (bool, error) { return flying, nil }),
		WarmerConfig{Now: func() time.Time { return now }}, nil)
	require.NoError(t, err)

	warmer.keep(t.Context())
	assert.Zero(t, model.count, "nobody flying")

	flying = true
	warmer.keep(t.Context())
	warmer.keep(t.Context())
	assert.Equal(t, 1, model.count, "loaded as the pilot connects, and not again at every check")

	now = now.Add(11 * time.Minute)
	warmer.keep(t.Context())
	assert.Equal(t, 2, model.count)

	now, model.err = now.Add(11*time.Minute), errors.New("host asleep")
	warmer.keep(t.Context())
	model.err = nil
	warmer.keep(t.Context())
	assert.Equal(t, 4, model.count, "a failure is tried again at the next check")
}

func TestOllamaLoadAsksNothing(t *testing.T) {
	var asked map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/generate", r.URL.Path)
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&asked))
		_, _ = w.Write([]byte(`{"model":"m","response":"","done":true,"done_reason":"load"}`))
	}))
	defer server.Close()
	provider, err := NewOllama(OllamaConfig{URL: server.URL, Model: "m"})
	require.NoError(t, err)
	require.NoError(t, provider.Load(t.Context()))
	assert.NotContains(t, asked, "prompt")
	assert.Equal(t, "30m", asked["keep_alive"])
}
