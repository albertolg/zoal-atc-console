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

// Ground and Tower are two people: every position at a field sounds different
// while there are voices left to give, and every one of them from the field's
// own accent.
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

// A station keeps its voice: the pilot who heard Tower once hears the same
// person clear them to land.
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

// Flown at Montreal: Delivery, Ground and Tower were given voices 9, 10 and 8
// — three British speakers at a Canadian field — before the pool knew about
// accents. A voice held from outside the pool is given up for one inside it,
// so the field changes accent without anybody clearing Redis, and the three
// stay three different people.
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

// Past the last voice they are shared as evenly as they can be.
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

// A centre has no airport, so its voice is not chosen around the voices of
// every other position that has none: each keeps to itself, and keeps its own.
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
