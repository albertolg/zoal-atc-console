package redis_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

var (
	ottawaRamp  = frequency.FieldSite(geo.At(45.320, -75.665))
	memphisRamp = frequency.FieldSite(geo.At(35.042, -89.977))
)

const sharedGround = contract.FrequencyHz(121_900_000)

// Two distant fields can share a channel, and neither holds up the other.
func TestAChannelIsHeldOnlyInRangeOfTheVoiceOnIt(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	now := time.Now().Truncate(time.Millisecond)
	memphis := frequency.NextUpHolder("KMEM_GND")
	require.NoError(t, store.Occupy(ctx, sharedGround, memphisRamp, memphis, now.Add(5*time.Second)))
	require.NoError(t, store.Occupy(ctx, sharedGround, ottawaRamp, frequency.NextUpHolder("CYOW_GND"), now.Add(2*time.Second)))

	quietAt := func(site frequency.Site, except ...string) time.Duration {
		quiet, err := store.QuietFrom(ctx, sharedGround, site, now, except...)
		require.NoError(t, err)
		return quiet.Sub(now)
	}
	assert.Equal(t, 2*time.Second+frequency.Gap, quietAt(ottawaRamp))
	assert.Equal(t, 5*time.Second+frequency.Gap, quietAt(memphisRamp), "Ottawa's hold did not replace Memphis's")
	assert.Equal(t, 5*time.Second+frequency.Gap, quietAt(frequency.Site{}), "a place not known waits for everybody")
	assert.Zero(t, quietAt(memphisRamp, frequency.AnyNextUp))

	busy := func(site frequency.Site) float64 {
		fraction, err := store.Busy(ctx, sharedGround, site, 10*time.Second, now.Add(10*time.Second))
		require.NoError(t, err)
		return fraction
	}
	assert.InDelta(t, 0.2, busy(ottawaRamp), 0.05)
	assert.InDelta(t, 0.5, busy(memphisRamp), 0.05)

	require.NoError(t, store.Release(ctx, sharedGround, memphis))
	assert.Zero(t, quietAt(memphisRamp))
	assert.Less(t, busy(memphisRamp), 0.1, "a release ends the claim where it was made")
	assert.InDelta(t, 0.2, busy(ottawaRamp), 0.05)
}

func TestAFieldsWaitsAreItsOwn(t *testing.T) {
	ctx := t.Context()
	store := occupancyStore(t)
	now := time.Now().Truncate(time.Millisecond)
	require.NoError(t, store.Waited(ctx, sharedGround, memphisRamp, "mem", now, 30*time.Second))
	require.NoError(t, store.Waited(ctx, sharedGround, ottawaRamp, "yow", now, time.Second))
	moved := ottawaRamp
	moved.LatitudeDeg += 0.01
	require.NoError(t, store.Waited(ctx, sharedGround, moved, "yow", now, time.Second), "reclaimed, the aircraft having moved")

	p95, count, err := store.WaitedFor(ctx, sharedGround, ottawaRamp, time.Minute, now)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, time.Second, p95)
}

func TestWhatIsOwedOutOfRangeHoldsNobodyUp(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewHearingStore(client)
	require.NoError(t, store.Expect(ctx, "mem-1", sharedGround, memphisRamp, []string{"real-m"}, time.Minute))

	owed, err := store.OwedOn(ctx, sharedGround, ottawaRamp)
	require.NoError(t, err)
	assert.Empty(t, owed)
	owed, err = store.OwedOn(ctx, sharedGround, memphisRamp)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"mem-1": {"real-m"}}, owed, "reading it from Ottawa did not forget it")
}

// A claim with no site can still be written by another build during a rollout.
func TestAClaimWrittenBeforeSitesCountsEverywhere(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewOccupancyStore(client)
	now := time.Now().Truncate(time.Millisecond)
	until := strconv.FormatInt(now.Add(2*time.Second).UnixMilli(), 10)
	key := client.Key("frequency", "busy", strconv.Itoa(int(sharedGround)))
	require.NoError(t, client.Raw().HSet(ctx, key, "pilot:real", until).Err())

	quiet, err := store.QuietFrom(ctx, sharedGround, ottawaRamp, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(2*time.Second+frequency.Gap), quiet)
}
