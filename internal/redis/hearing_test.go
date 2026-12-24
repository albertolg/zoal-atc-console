package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func TestAHearingIsOwedUntilEachListenerHasHeardIt(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewHearingStore(client)

	owed, err := store.Owed(ctx, "tx-1")
	require.NoError(t, err)
	assert.Empty(t, owed, "nothing was expected")

	require.NoError(t, store.Expect(ctx, "tx-1", 121900000, frequency.Site{}, []string{"real-a", "real-b"}, time.Minute))
	require.NoError(t, store.Heard(ctx, "tx-1", "real-a"))
	owed, err = store.Owed(ctx, "tx-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"real-b"}, owed)

	require.NoError(t, store.Heard(ctx, "tx-1", "real-b"))
	owed, err = store.Owed(ctx, "tx-1")
	require.NoError(t, err)
	assert.Empty(t, owed)

	require.NoError(t, store.Expect(ctx, "tx-2", 121900000, frequency.Site{}, []string{"real-a"}, 50*time.Millisecond))
	time.Sleep(120 * time.Millisecond)
	owed, err = store.Owed(ctx, "tx-2")
	require.NoError(t, err)
	assert.Empty(t, owed, "a hearing nobody answered lapses")
}

// A channel is owed what was said on it and nothing said elsewhere, and a
// hearing everybody has heard is forgotten (#1138).
func TestAChannelIsOwedWhatWasSaidOnIt(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewHearingStore(client)

	require.NoError(t, store.Expect(ctx, "gnd-1", 121900000, frequency.Site{}, []string{"real-a"}, time.Minute))
	require.NoError(t, store.Expect(ctx, "twr-1", 118700000, frequency.Site{}, []string{"real-b"}, time.Minute))
	owed, err := store.OwedOn(ctx, 121900000, frequency.Site{})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"gnd-1": {"real-a"}}, owed)

	require.NoError(t, store.Heard(ctx, "gnd-1", "real-a"))
	owed, err = store.OwedOn(ctx, 121900000, frequency.Site{})
	require.NoError(t, err)
	assert.Empty(t, owed)
}

// Something said to nobody holds the channel for nobody, and a hearing given no
// length still ends: a listener that never answers must not close a frequency.
func TestAHearingAlwaysEndsAndNeedsSomebodyToHearIt(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewHearingStore(client)
	const ground = 121900000
	require.NoError(t, store.Expect(t.Context(), "unheard", ground, frequency.Site{}, nil, time.Minute))
	owed, err := store.OwedOn(t.Context(), ground, frequency.Site{})
	require.NoError(t, err)
	assert.Empty(t, owed)

	require.NoError(t, store.Expect(t.Context(), "tx-1", ground, frequency.Site{}, []string{"real-a"}, 0))
	left, err := client.Raw().PTTL(t.Context(), client.Key("frequency", "hearing", "tx-1")).Result()
	require.NoError(t, err)
	assert.Positive(t, left)
	assert.LessOrEqual(t, left, frequency.LongestHearing)
}
