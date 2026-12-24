package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A pilot whose socket went quiet reconnects to another console, which takes
// the flight with a newer epoch; the old socket is closed after that. With two
// consoles projecting presence the old connection's close, and its
// capabilities, can be read after the new connection's open, and must not
// overwrite it.
func TestAnOlderConnectionsPresenceDoesNotOverwriteTheNewerOne(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewFlightStore(client, time.Hour)
	ctx := t.Context()
	opened := time.Now().UTC().Truncate(time.Millisecond)

	require.NoError(t, store.Opened(ctx, "ACA252", "install-1", 7, opened))
	require.NoError(t, store.Capable(ctx, "ACA252", 7, []string{"taxi_route_v1"}, contract.LanguageOf("fr")))
	// The old connection's, read late: its open, its capabilities and its
	// close, which on the clock came after the new connection opened.
	require.NoError(t, store.Opened(ctx, "ACA252", "install-1", 6, opened.Add(-time.Minute)))
	require.NoError(t, store.Capable(ctx, "ACA252", 6, nil, contract.LanguageOf("en")))
	require.NoError(t, store.Closed(ctx, "ACA252", 6, opened.Add(time.Second)))

	record, found, err := store.Load(ctx, "ACA252")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, opened, record.ConnectedAt.UTC())
	assert.True(t, record.DisconnectedAt.IsZero(), "the live connection was recorded as closed")
	assert.Equal(t, []string{"taxi_route_v1"}, record.Capabilities)
	assert.Equal(t, "fr", record.Language.Code())

	// A connection's own close read before its open leaves it closed.
	require.NoError(t, store.Closed(ctx, "ACA252", 8, opened.Add(2*time.Minute)))
	require.NoError(t, store.Opened(ctx, "ACA252", "install-1", 8, opened.Add(time.Minute)))
	record, _, err = store.Load(ctx, "ACA252")
	require.NoError(t, err)
	assert.False(t, record.DisconnectedAt.IsZero())
}
