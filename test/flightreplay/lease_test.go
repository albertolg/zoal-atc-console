package flightreplay_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The replay holds the flight itself, and the whole transcript depends on it.
//
// Every transmission is gated on the aeroplane being connected, and
// connectedness is read from the lease rather than stored — so a replay that
// drops the lease goes on producing a transcript while nothing it says reaches
// a radio. The conversation record is written from committed outcomes, which is
// exactly why that failure looks like success.
//
// It happened. `Renew` reports the leases it has *lost*, not the ones it kept,
// and reading an empty result as failure stopped the renewal on its first
// successful tick.
func TestRenewingKeepsTheFlightHeld(t *testing.T) {
	ctx := t.Context()
	shared, err := redisstore.Open(ctx, redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })

	ownership, err := redisstore.NewOwnershipStore(shared, "replay", 0)
	require.NoError(t, err)

	const id = "7a90cf648896d57d"
	lease, err := ownership.Claim(ctx, id)
	require.NoError(t, err)

	_, _, held := ownership.Holder(ctx, id)
	require.True(t, held, "claimed")

	lost, err := ownership.Renew(ctx, lease)
	require.NoError(t, err)
	assert.Empty(t, lost, "nothing was lost, which is what a good renewal looks like")

	console, epoch, held := ownership.Holder(ctx, id)
	assert.True(t, held, "and the flight is still held afterwards")
	assert.Equal(t, "replay", console)
	assert.Equal(t, lease.Epoch, epoch)
}
