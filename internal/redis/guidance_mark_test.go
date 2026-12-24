package redis_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// A cockpit's taxi lights are drawn again only when the route is another one,
// whichever console asks; a forgotten route is drawn again even if it is the
// same.
func TestARouteIsNewToACockpitOnce(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewGuidanceMarkStore(first), redisstore.NewGuidanceMarkStore(second)
	changed := func(store *redisstore.GuidanceMarkStore, flight, station, route string) bool {
		t.Helper()
		changed, err := store.Changed(t.Context(), flight, contract.RoleGround, station, route)
		require.NoError(t, err)
		return changed
	}

	assert.True(t, changed(a, "flight-1", "CYOW_GND", "A B"))
	assert.False(t, changed(b, "flight-1", "CYOW_GND", "A B"), "already drawn")
	assert.True(t, changed(b, "flight-1", "CYOW_GND", "A C"))
	assert.True(t, changed(a, "flight-1", "CYOW_GND", "A B"), "back to the first is a change")
	assert.True(t, changed(a, "flight-2", "CYOW_GND", "A B"), "another cockpit has not seen it")
	assert.True(t, changed(a, "flight-1", "CYOW_APN", "A B"), "nor has this one from another position")

	require.NoError(t, b.Forget(t.Context(), "flight-1", contract.RoleGround, "CYOW_GND"))
	assert.True(t, changed(a, "flight-1", "CYOW_GND", "A B"))
	assert.False(t, changed(a, "flight-1", "CYOW_APN", "A B"), "forgetting one position's leaves the other's")
}
