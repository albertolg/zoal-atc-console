package redis_test

import (
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func voiceStore(t *testing.T) *redisstore.VoiceStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewVoiceStore(client)
}

var american = transmission.VoicesFor(transmission.AccentAmerican)

// Every position at a field sounds different while there are voices left to
// give, and all of them speak in the field's own accent.
func TestEveryPositionAtAFieldHasItsOwnVoice(t *testing.T) {
	store := voiceStore(t)
	stations := []string{"KLGA_DEL", "KLGA_GND", "KLGA_TWR", "KLGA_DEP", "KLGA_APP", "KLGA_GND_2", "KLGA_TWR_2"}
	seen := map[int]string{}
	for _, station := range stations {
		voice, err := store.Voice(t.Context(), "KLGA", station, american)
		require.NoError(t, err)
		assert.Contains(t, american, voice)
		assert.NotContains(t, seen, voice, "%s shares a voice with %s", station, seen[voice])
		seen[voice] = station
	}
}

// A station keeps its voice from one call to the next.
func TestAStationKeepsItsVoice(t *testing.T) {
	store := voiceStore(t)
	first, err := store.Voice(t.Context(), "CYOW", "CYOW_TWR", american)
	require.NoError(t, err)
	for _, other := range []string{"CYOW_GND", "CYOW_DEL", "CYOW_APP"} {
		_, err := store.Voice(t.Context(), "CYOW", other, american)
		require.NoError(t, err)
	}
	again, err := store.Voice(t.Context(), "CYOW", "CYOW_TWR", american)
	require.NoError(t, err)
	assert.Equal(t, first, again)
}

// A voice held from outside the pool is replaced by one inside it, so a field
// can change accent without clearing Redis, and its positions still have
// different voices.
func TestAVoiceFromTheWrongAccentIsReassigned(t *testing.T) {
	store := voiceStore(t)
	british := transmission.VoicesFor(transmission.AccentBritish)
	for _, station := range []string{"CYUL_DEL", "CYUL_GND", "CYUL_TWR"} {
		voice, err := store.Voice(t.Context(), "CYUL", station, british)
		require.NoError(t, err)
		require.Contains(t, british, voice)
	}

	seen := map[int]bool{}
	for _, station := range []string{"CYUL_DEL", "CYUL_GND", "CYUL_TWR"} {
		voice, err := store.Voice(t.Context(), "CYUL", station, american)
		require.NoError(t, err)
		assert.Contains(t, american, voice, "%s is American now", station)
		assert.False(t, seen[voice], "%s shares a voice", station)
		seen[voice] = true
	}
}

// Two consoles hearing a station for the first time at once agree on its voice.
func TestConsolesAgreeOnAStationsVoice(t *testing.T) {
	store := voiceStore(t)
	var wg sync.WaitGroup
	voices := make([]int, 8)
	for i := range voices {
		wg.Go(func() {
			voice, err := store.Voice(t.Context(), "KDCA", "KDCA_TWR", american)
			assert.NoError(t, err)
			voices[i] = voice
		})
	}
	wg.Wait()
	for _, voice := range voices {
		assert.Equal(t, voices[0], voice)
	}
}

// Once the voices run out they are shared as evenly as possible.
func TestVoicesAreSharedEvenlyOnceTheyRunOut(t *testing.T) {
	store := voiceStore(t)
	pool := []int{1, 2, 3}
	used := map[int]int{}
	for _, station := range []string{"a", "b", "c", "d", "e", "f"} {
		voice, err := store.Voice(t.Context(), "CYYZ", station, pool)
		require.NoError(t, err)
		used[voice]++
	}
	assert.Equal(t, map[int]int{1: 2, 2: 2, 3: 2}, used)
}

// A centre has no airport, so its voice is chosen independently of every other
// position that has none.
func TestAStationWithNoFieldIsItsOwnFacility(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewVoiceStore(client)
	voices := map[string]int{}
	for _, station := range []string{"CZYZ_CTR", "CZUL_CTR"} {
		voice, err := store.Voice(t.Context(), " ", station, []int{7, 8, 9})
		require.NoError(t, err)
		voices[station] = voice
	}
	for station, voice := range voices {
		held, err := client.Raw().HGetAll(t.Context(), client.Key("voices", station)).Result()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{station: strconv.Itoa(voice)}, held)
	}
}
