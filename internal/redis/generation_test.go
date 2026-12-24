package redis_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// The aircraft echoes a number back and whichever console is listening has to
// know which transmission it means, so two consoles never hand one out twice.
func TestTwoConsolesNeverGiveOneAircraftTheSameGeneration(t *testing.T) {
	a, b := redisClients(t)
	stores := []*redisstore.GenerationStore{redisstore.NewGenerationStore(a), redisstore.NewGenerationStore(b)}

	const each = 20
	var mu sync.Mutex
	var given []uint64
	var wait sync.WaitGroup
	for _, store := range stores {
		wait.Go(func() {
			for range each {
				next, err := store.Next(t.Context(), "ACA252")
				if !assert.NoError(t, err) {
					return
				}
				mu.Lock()
				given = append(given, next)
				mu.Unlock()
			}
		})
	}
	wait.Wait()
	want := make([]uint64, 0, 2*each)
	for n := range uint64(2 * each) {
		want = append(want, n+1)
	}
	assert.ElementsMatch(t, want, given, "each number once, and never zero")

	other, err := stores[0].Next(t.Context(), "WJA100")
	require.NoError(t, err)
	assert.Equal(t, uint64(1), other, "another aircraft counts for itself")

	left, err := a.Raw().PTTL(t.Context(), a.Key("transmission-generation", "ACA252")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 23*time.Hour, "a counter that restarted mid-flight would match an old acknowledgement")
}

// The client sends no acknowledgement at all for generation zero.
func TestAGenerationThatWouldSilenceAcknowledgementsIsRefused(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewGenerationStore(client)
	key := client.Key("transmission-generation", "ACA252")
	require.NoError(t, client.Raw().Set(t.Context(), key, -1, time.Minute).Err())
	_, err := store.Next(t.Context(), "ACA252")
	require.ErrorContains(t, err, "ACA252")

	require.NoError(t, client.Raw().Set(t.Context(), key, "not a number", time.Minute).Err())
	_, err = store.Next(t.Context(), "ACA252")
	require.Error(t, err)
	_, err = store.Next(t.Context(), " ")
	require.Error(t, err)
}
