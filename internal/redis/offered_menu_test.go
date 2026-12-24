package redis_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// One menu per position, the newest state's standing: a menu read from an
// older state, arriving late from another console, does not replace it.
func TestOfferedMenusAreKeptPerPositionNewestStateFirst(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewOfferedMenuStore(client)
	ctx := t.Context()
	menu := func(label string, version uint64) atcruntime.MenuEvent {
		return atcruntime.MenuEvent{Role: contract.RoleDeparture, FlightID: "f", StationID: "LEZL_DEP", StateVersion: version,
			Menu: contract.Menu{Items: []contract.MenuItem{{Key: label, Label: label}}}}
	}

	_, found, err := store.OfferedMenu(ctx, "f", contract.RoleDeparture, "LEZL_DEP")
	require.NoError(t, err)
	assert.False(t, found)

	require.NoError(t, store.KeepMenu(ctx, menu("check_in", 3)))
	require.NoError(t, store.KeepMenu(ctx, menu("stale", 2)))
	kept, found, err := store.OfferedMenu(ctx, "f", contract.RoleDeparture, "LEZL_DEP")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "check_in", kept.Items[0].Key)

	require.NoError(t, store.KeepMenu(ctx, menu("radio_check", 3)))
	kept, _, err = store.OfferedMenu(ctx, "f", contract.RoleDeparture, "LEZL_DEP")
	require.NoError(t, err)
	assert.Equal(t, "radio_check", kept.Items[0].Key, "the same state asked again replaces it")

	_, found, err = store.OfferedMenu(ctx, "f", contract.RoleApproach, "LEZL_APP")
	require.NoError(t, err)
	assert.False(t, found, "per position")
}
