package redis_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func TestModelCompletionIsCanonicalAcrossConsoleInstances(t *testing.T) {
	prefix := redistest.Prefix(t)
	first, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
	require.NoError(t, err)
	second, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close(); _ = second.Close() })
	a := redisstore.NewModelCompletionStore(first, time.Minute)
	b := redisstore.NewModelCompletionStore(second, time.Minute)

	canonical := contract.ModelResponse{
		RequestID: "request-1", Task: contract.ModelTaskJudge, Text: `{"intent":"radio_check"}`,
		Raw: "provider transport evidence", Provider: "ollama", Model: "one",
		PromptSHA256: strings.Repeat("a", 64), CompletedAt: time.Now(),
	}
	loser := canonical
	loser.Model = "two"
	stored, err := a.SaveIfAbsent(context.Background(), "same-fingerprint", canonical)
	require.NoError(t, err)
	assert.Equal(t, "one", stored.Model)
	stored, err = b.SaveIfAbsent(context.Background(), "same-fingerprint", loser)
	require.NoError(t, err)
	assert.Equal(t, "one", stored.Model)
	loaded, found, err := b.Load(context.Background(), "same-fingerprint")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, canonical.RequestID, loaded.RequestID)
	assert.Equal(t, canonical.Text, loaded.Text)
	assert.Equal(t, canonical.Model, loaded.Model)
	assert.Empty(t, loaded.Raw, "provider transport evidence belongs in the process log, not Redis")
	assert.True(t, canonical.CompletedAt.Equal(loaded.CompletedAt))
}

// An answer that is not one is never made canonical: every other console would
// read it back in place of asking the model.
func TestAnEmptyCompletionIsNotShared(t *testing.T) {
	store := redisstore.NewModelCompletionStore(isolatedClient(t), 0)
	empty := judgedCompletion()
	empty.Text = ""
	_, err := store.SaveIfAbsent(t.Context(), "fingerprint", empty)
	require.Error(t, err)
	_, found, err := store.Load(t.Context(), "fingerprint")
	require.NoError(t, err)
	assert.False(t, found)

	saved, err := store.SaveIfAbsent(t.Context(), "fingerprint", judgedCompletion())
	require.NoError(t, err)
	assert.Equal(t, "one", saved.Model, "and does not stand in the way of a real one")
}
