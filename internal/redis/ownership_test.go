package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// facility returns two console instances sharing one keyspace, which is the
// only configuration in which ownership means anything.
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

	// The epoch is what lets work produced for a dropped connection be
	// recognised and dropped rather than read out to the next pilot, so it must
	// move even when the flight lands on a different console.
	second, err := b.Claim(t.Context(), "N172SP")
	require.NoError(t, err)
	assert.Greater(t, second.Epoch, first.Epoch)
}

func TestReleaseOnlyGivesUpYourOwnClaim(t *testing.T) {
	a, b := facility(t, time.Minute)

	held, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)

	// A console whose claim has already moved on must not be able to unlock the
	// flight underneath whoever holds it now.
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

	// Console A is partitioned out and B takes the flight over. A is still
	// holding a socket it may no longer speak on, and has to find that out.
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

	// A console killed outright never releases anything. Its flights have to
	// become claimable on their own, or a pilot redialling forever is the only
	// symptom anyone sees.
	_, err := a.Claim(t.Context(), "N172SP")
	require.NoError(t, err)

	assert.Eventually(t, func() bool {
		_, err := b.Claim(t.Context(), "N172SP")
		return err == nil
	}, 5*time.Second, 100*time.Millisecond)
}
