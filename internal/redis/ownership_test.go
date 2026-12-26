package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// facility returns two console instances sharing one keyspace.
func facility(t *testing.T, ttl time.Duration) (*redisstore.OwnershipStore, *redisstore.OwnershipStore) {
	t.Helper()
	prefix := redistest.Prefix(t)
	open := func(console string) *redisstore.OwnershipStore {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		store, err := redisstore.NewOwnershipStore(client, console, ttl)
		require.NoError(t, err)
		return store
	}
	return open("console-a"), open("console-b")
}

func TestOnlyOneConsoleHoldsAFlight(t *testing.T) {
	a, b := facility(t, time.Minute)

	lease, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)
	assert.Equal(t, "console-a", lease.Console)
	assert.NotZero(t, lease.Epoch)

	_, err = b.Claim(t.Context(), "N172SP")
	require.ErrorIs(t, err, gateway.ErrFlightOwned)
	assert.ErrorContains(t, err, "console-a", "the refusal should name who has it")

	console, epoch, held := b.Holder(t.Context(), "N172SP")
	assert.True(t, held)
	assert.Equal(t, "console-a", console)
	assert.Equal(t, lease.Epoch, epoch)
}

func TestEveryClaimGetsAFreshEpoch(t *testing.T) {
	a, b := facility(t, time.Minute)

	first, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)
	require.NoError(t, a.Release(t.Context(), first))

	// The epoch identifies work produced for a dropped connection, so it must
	// advance even when the flight lands on a different console.
	second, err := b.Claim(t.Context(), "N172SP")
	require.NoError(t, err)
	assert.Greater(t, second.Epoch, first.Epoch)
}

func TestReleaseOnlyGivesUpYourOwnClaim(t *testing.T) {
	a, b := facility(t, time.Minute)

	held, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)

	// A stale claim must not release the flight from whoever holds it now.
	stale := gateway.Lease{FlightID: "N172SP", Epoch: held.Epoch - 1, Console: "console-b"}
	require.NoError(t, b.Release(t.Context(), stale))

	_, _, stillHeld := a.Holder(t.Context(), "N172SP")
	assert.True(t, stillHeld)
	_, err = b.Claim(t.Context(), "N172SP")
	assert.ErrorIs(t, err, gateway.ErrFlightOwned)
}

func TestRenewReportsALeaseThatMovedOn(t *testing.T) {
	a, b := facility(t, time.Minute)

	held, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)
	kept, err := a.Claim(t.Context(), "N9000K")
	require.NoError(t, err)

	lost, err := a.Renew(t.Context(), held, kept)
	require.NoError(t, err)
	assert.Empty(t, lost)

	// Console A is partitioned out and B takes the flight over. A still holds a
	// socket it may no longer write to, and has to find that out.
	require.NoError(t, a.Release(t.Context(), held))
	_, err = b.Claim(t.Context(), "N172SP")
	require.NoError(t, err)

	lost, err = a.Renew(t.Context(), held, kept)
	require.NoError(t, err)
	require.Len(t, lost, 1)
	assert.Equal(t, "N172SP", lost[0].FlightID)
}

func TestALeaseExpiresWhenNobodyRenewsIt(t *testing.T) {
	a, b := facility(t, 300*time.Millisecond)

	// A console killed outright never releases anything, so its flights have to
	// become claimable on their own.
	_, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)

	assert.Eventually(t, func() bool {
		_, err := b.Claim(t.Context(), "N172SP")
		return err == nil
	}, 5*time.Second, 100*time.Millisecond)
}

// A reconnect to another console is judged by when the holder last heard the
// aircraft, and only what was written under the lease that stands counts.
func TestWhenAHolderLastHeardIsReadAgainstItsLease(t *testing.T) {
	a, b := facility(t, time.Minute)
	ctx := t.Context()
	at := time.Now().Truncate(time.Millisecond)

	_, known, err := b.LastHeard(ctx, "N172SP")
	require.NoError(t, err)
	assert.False(t, known, "nobody holds it")

	lease, err := a.Claim(ctx, "N172SP")
	require.NoError(t, err)
	_, known, err = b.LastHeard(ctx, "N172SP")
	require.NoError(t, err)
	assert.False(t, known, "its holder has written nothing down")

	require.NoError(t, a.RecordHeard(ctx, gateway.Heard{Lease: lease, At: at}))
	require.NoError(t, a.RecordHeard(ctx), "a console with no sockets has heard nobody")
	heard, known, err := b.LastHeard(ctx, "N172SP")
	require.NoError(t, err)
	require.True(t, known)
	assert.Equal(t, gateway.Heard{Lease: lease, At: at}, heard)

	// The same console holding it again, on a new socket it has not heard yet.
	require.NoError(t, a.Release(ctx, lease))
	_, err = a.Claim(ctx, "N172SP")
	require.NoError(t, err)
	_, known, err = b.LastHeard(ctx, "N172SP")
	require.NoError(t, err)
	assert.False(t, known, "the old socket's silence was held against the new one")
}

// Taking a flight from a silent console names the lease judged silent. Of two
// consoles that judge at once one takes it, and the silent one is fenced out.
func TestASilentLeaseIsTakenOverOnce(t *testing.T) {
	a, b := facility(t, time.Minute)
	ctx := t.Context()
	silent, err := a.Claim(ctx, "N172SP")
	require.NoError(t, err)
	require.NoError(t, a.RecordHeard(ctx, gateway.Heard{Lease: silent, At: time.Now()}))

	taken, err := b.Supersede(ctx, silent)
	require.NoError(t, err)
	assert.Equal(t, "console-b", taken.Console)
	assert.Equal(t, "N172SP", taken.FlightID)
	assert.Greater(t, taken.Epoch, silent.Epoch)

	_, err = a.Supersede(ctx, silent)
	require.ErrorIs(t, err, gateway.ErrFlightOwned)
	require.ErrorContains(t, err, "console-b")

	holds, err := a.Holds(ctx, silent)
	require.NoError(t, err)
	assert.False(t, holds)
	holds, err = a.Holds(ctx, taken)
	require.NoError(t, err)
	assert.True(t, holds)
	lost, err := a.Renew(ctx, silent)
	require.NoError(t, err)
	assert.Equal(t, []gateway.Lease{silent}, lost)
	_, known, err := a.LastHeard(ctx, "N172SP")
	require.NoError(t, err)
	assert.False(t, known, "what the old holder heard says nothing of the new one")
}

// A lease that ran out while it was being judged is claimed, not taken over.
func TestALeaseThatIsGoneCannotBeSuperseded(t *testing.T) {
	a, b := facility(t, time.Minute)
	lease, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)
	require.NoError(t, a.Release(t.Context(), lease))

	_, err = b.Supersede(t.Context(), lease)
	require.ErrorIs(t, err, gateway.ErrFlightOwned)
	_, _, held := b.Holder(t.Context(), "N172SP")
	assert.False(t, held)
	holds, err := a.Holds(t.Context(), lease)
	require.NoError(t, err)
	assert.False(t, holds)
}

// Redis forgets its scripts when it restarts. Every lease has to survive the
// first renewal after that, or every pilot is dropped at once.
func TestLeasesAreRenewedAfterRedisForgetsItsScripts(t *testing.T) {
	// Uses its own server, because flushing scripts affects every client of
	// one.
	client, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: "renew"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store, err := redisstore.NewOwnershipStore(client, "console-a", time.Minute)
	require.NoError(t, err)
	var leases []gateway.Lease
	for _, flight := range []string{"N172SP", "N9000K"} {
		lease, err := store.Claim(t.Context(), flight)
		require.NoError(t, err)
		leases = append(leases, lease)
	}
	for range 2 {
		require.NoError(t, client.Raw().ScriptFlush(t.Context()).Err())
		lost, err := store.Renew(t.Context(), leases...)
		require.NoError(t, err)
		assert.Empty(t, lost)
	}
}

func TestAnOwnershipStoreNeedsAConsoleToOwnFor(t *testing.T) {
	client, _ := redisClients(t)
	_, err := redisstore.NewOwnershipStore(nil, "console-a", time.Minute)
	require.Error(t, err)
	_, err = redisstore.NewOwnershipStore(client, " ", time.Minute)
	require.Error(t, err)

	store, err := redisstore.NewOwnershipStore(client, "console-a", 0)
	require.NoError(t, err)
	assert.Equal(t, redisstore.DefaultLeaseTTL, store.TTL(), "a lease always runs out")
	_, err = store.Claim(t.Context(), "")
	require.Error(t, err)
}

// The gateway judges its own health by these answers. A Redis it cannot reach
// is an error, never a flight that is free or a lease that was lost.
func TestOwnershipWithNoRedisIsAnErrorAndNotAnAnswer(t *testing.T) {
	client, _ := redisClients(t)
	store, err := redisstore.NewOwnershipStore(client, "console-a", time.Minute)
	require.NoError(t, err)
	ctx := t.Context()
	lease, err := store.Claim(ctx, "N172SP")
	require.NoError(t, err)
	lost, err := store.Renew(ctx)
	require.NoError(t, err)
	assert.Empty(t, lost)

	require.NoError(t, client.Close())
	_, err = store.Renew(ctx)
	require.Error(t, err, "a console holding nothing still finds out Redis is gone")
	lost, err = store.Renew(ctx, lease)
	require.Error(t, err)
	assert.Empty(t, lost, "an unanswered renewal is not a lost lease")
	_, err = store.Claim(ctx, "N9000K")
	require.Error(t, err)
	require.NotErrorIs(t, err, gateway.ErrFlightOwned)
	_, err = store.Supersede(ctx, lease)
	require.Error(t, err)
	require.NotErrorIs(t, err, gateway.ErrFlightOwned)
	_, err = store.Holds(ctx, lease)
	require.Error(t, err)
	_, _, err = store.LastHeard(ctx, "N172SP")
	require.Error(t, err)
	require.Error(t, store.RecordHeard(ctx, gateway.Heard{Lease: lease, At: time.Now()}))
	require.Error(t, store.Release(ctx, lease))
}

func TestHoldersOfManyFlightsAreTheHoldersOfEach(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	a, err := redisstore.NewOwnershipStore(client, "console-a", 0)
	require.NoError(t, err)
	b, err := redisstore.NewOwnershipStore(client, "console-b", 0)
	require.NoError(t, err)
	first, err := a.Claim(t.Context(), "one")
	require.NoError(t, err)
	require.NoError(t, a.Release(t.Context(), first))
	_, err = b.Claim(t.Context(), "one")
	require.NoError(t, err)
	_, err = a.Claim(t.Context(), "two")
	require.NoError(t, err)

	holders, err := a.Holders(t.Context(), []string{"one", "nobody", "two"})
	require.NoError(t, err)
	assert.Equal(t, map[string]flight.Holding{
		"one": {Console: "console-b", Epoch: 2}, "two": {Console: "console-a", Epoch: 1},
	}, holders)

	require.NoError(t, client.Close())
	_, err = a.Holders(t.Context(), []string{"one"})
	require.Error(t, err)
}
