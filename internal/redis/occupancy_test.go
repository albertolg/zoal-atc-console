package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func occupancyStore(t *testing.T) *redisstore.OccupancyStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewOccupancyStore(client)
}

func TestAChannelIsQuietOnlyAfterEveryVoiceAndAGap(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	const tower, ground = contract.FrequencyHz(118_800_000), contract.FrequencyHz(121_900_000)
	now := time.Now().Truncate(time.Millisecond)

	quiet, err := store.QuietFrom(ctx, tower, frequency.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now, quiet, "nobody has spoken")

	require.NoError(t, store.Occupy(ctx, tower, frequency.Site{}, frequency.ControllerHolder("CYOW_TWR"), now.Add(3*time.Second)))
	require.NoError(t, store.Occupy(ctx, tower, frequency.Site{}, frequency.PilotHolder("real"), now.Add(5*time.Second)))
	quiet, err = store.QuietFrom(ctx, tower, frequency.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(5*time.Second+frequency.Gap), quiet, "the latest voice, then the gap")

	other, err := store.QuietFrom(ctx, ground, frequency.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now, other, "one channel's voices are not another's")

	require.NoError(t, store.Release(ctx, tower, frequency.PilotHolder("real")))
	quiet, err = store.QuietFrom(ctx, tower, frequency.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(3*time.Second+frequency.Gap), quiet, "a released claim stops counting")

	require.NoError(t, store.Occupy(ctx, tower, frequency.Site{}, frequency.ControllerHolder("CYOW_TWR"), now.Add(time.Second)))
	quiet, err = store.QuietFrom(ctx, tower, frequency.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(time.Second+frequency.Gap), quiet, "a holder's later claim replaces its earlier one")

	quiet, err = store.QuietFrom(ctx, tower, frequency.Site{}, now.Add(10*time.Second))
	require.NoError(t, err)
	assert.Equal(t, now.Add(10*time.Second), quiet, "a claim long over leaves the channel quiet")
}

func TestAnOccupiedChannelExpires(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	const tower = contract.FrequencyHz(118_800_000)
	now := time.Now()
	require.NoError(t, store.Occupy(ctx, tower, frequency.Site{}, frequency.PilotHolder("gone"), now.Add(200*time.Millisecond)))
	require.Eventually(t, func() bool {
		quiet, err := store.QuietFrom(ctx, tower, frequency.Site{}, time.Unix(0, 0))
		return err == nil && quiet.Equal(time.Unix(0, 0))
	}, 3*time.Second, 50*time.Millisecond, "the key outlived its last claim and the gap")
}

// What a channel carried over a window is kept for staffing (#1094): every
// claim, two voices at once counted once, and a release cutting a claim short.
func TestAChannelsLoadIsWhatItCarried(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	const ground = contract.FrequencyHz(121_900_000)
	start := time.Now()

	busy, err := store.Busy(ctx, ground, frequency.Site{}, time.Minute, start)
	require.NoError(t, err)
	assert.Zero(t, busy, "nothing said")

	require.NoError(t, store.Occupy(ctx, ground, frequency.Site{}, frequency.ControllerHolder("CYYZ_GND"), start.Add(6*time.Second)))
	require.NoError(t, store.Occupy(ctx, ground, frequency.Site{}, frequency.PilotHolder("ai:tt:1"), start.Add(3*time.Second)))
	busy, err = store.Busy(ctx, ground, frequency.Site{}, 10*time.Second, start.Add(10*time.Second))
	require.NoError(t, err)
	assert.InDelta(t, 0.6, busy, 0.05, "six seconds of ten, the overlap once")

	// The same holder again replaces its claim; a release ends it now.
	require.NoError(t, store.Occupy(ctx, ground, frequency.Site{}, frequency.ControllerHolder("CYYZ_GND"), time.Now().Add(time.Hour)))
	require.NoError(t, store.Release(ctx, ground, frequency.ControllerHolder("CYYZ_GND")))
	busy, err = store.Busy(ctx, ground, frequency.Site{}, 10*time.Minute, time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.Less(t, busy, 0.05, "the hour-long claim was released at once")
}

// A holder named in except is not counted: an aircraft is not held up by the
// window kept for its own readback (#1143).
func TestAChannelIsQuietForTheAircraftItIsKeptFor(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	const ground = contract.FrequencyHz(121_900_000)
	now := time.Now().Truncate(time.Millisecond)
	require.NoError(t, store.Occupy(ctx, ground, frequency.Site{}, frequency.ReadbackHolder("ai:a"), now.Add(frequency.ReadbackWindow)))

	quiet, err := store.QuietFrom(ctx, ground, frequency.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(frequency.ReadbackWindow+frequency.Gap), quiet, "everybody else waits")
	quiet, err = store.QuietFrom(ctx, ground, frequency.Site{}, now, frequency.ReadbackHolder("ai:a"))
	require.NoError(t, err)
	assert.Equal(t, now, quiet, "the aircraft it is kept for does not")
}

// How long transmissions waited for a channel is kept per channel, one per
// transmission, and read back over a window as its 95th percentile (#1103).
func TestAChannelsWaitsAreKeptAndReadAsTheirP95(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	const ground, tower = contract.FrequencyHz(121_900_000), contract.FrequencyHz(118_350_000)
	now := time.Now().Truncate(time.Millisecond)

	p95, n, err := store.WaitedFor(ctx, ground, frequency.Site{}, 5*time.Minute, now)
	require.NoError(t, err)
	assert.Zero(t, p95)
	assert.Zero(t, n, "nothing has waited")

	for i := 1; i <= 20; i++ {
		at := now.Add(-time.Duration(i) * 10 * time.Second)
		require.NoError(t, store.Waited(ctx, ground, frequency.Site{}, "tx-"+string(rune('a'+i)), at, time.Duration(i)*time.Second))
	}
	require.NoError(t, store.Waited(ctx, ground, frequency.Site{}, "tx-b", now.Add(-20*time.Second), 2*time.Second), "a reclaimed transmission recorded again")
	require.NoError(t, store.Waited(ctx, ground, frequency.Site{}, "tx-old", now.Add(-6*time.Minute), time.Minute))
	require.NoError(t, store.Waited(ctx, tower, frequency.Site{}, "tx-tower", now, time.Minute))

	p95, n, err = store.WaitedFor(ctx, ground, frequency.Site{}, 5*time.Minute, now)
	require.NoError(t, err)
	assert.Equal(t, 20, n, "one per transmission, inside the window, on this channel")
	assert.Equal(t, 19*time.Second, p95)

	_, n, err = store.WaitedFor(ctx, ground, frequency.Site{}, time.Minute, now)
	require.NoError(t, err)
	assert.Equal(t, 6, n, "a shorter window holds fewer")
}

// A clock a little behind makes a transmission seem to go out before it was
// ready. That is no wait, and not one that pulls the others down.
func TestAWaitIsNeverLessThanNone(t *testing.T) {
	store := occupancyStore(t)
	const ground = contract.FrequencyHz(121_900_000)
	now := time.Now()
	require.NoError(t, store.Waited(t.Context(), ground, frequency.Site{}, "tx-1", now, -time.Second))
	wait, count, err := store.WaitedFor(t.Context(), ground, frequency.Site{}, time.Minute, now)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Zero(t, wait)
}
