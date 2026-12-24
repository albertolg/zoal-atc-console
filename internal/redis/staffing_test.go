package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A field's staffing is one record every console agrees on: a console that
// read an older one cannot write over a newer one (#1094).
func TestStaffingIsReplacedOnlyFromTheRevisionRead(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewStaffingStore(client)

	empty, err := store.Staffed(ctx, "CYYZ", contract.RoleGround)
	require.NoError(t, err)
	assert.Zero(t, empty.Revision, "nobody has written it")
	assert.Empty(t, empty.Open, "combined")

	at := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	split := routing.Staffed{Open: []routing.OpenPosition{{Station: "CYYZ_GND"}, {Station: "CYYZ_N_GND", Since: at}}, CheckedAt: at}
	won, err := store.Replace(ctx, "CYYZ", contract.RoleGround, 0, split)
	require.NoError(t, err)
	require.True(t, won)

	lost, err := store.Replace(ctx, "CYYZ", contract.RoleGround, 0, routing.Staffed{CheckedAt: at})
	require.NoError(t, err)
	assert.False(t, lost, "written from a revision that is gone")

	read, err := store.Staffed(ctx, "cyyz", contract.RoleGround)
	require.NoError(t, err)
	assert.Equal(t, int64(1), read.Revision)
	require.Len(t, read.Open, 2)
	assert.Equal(t, "CYYZ_N_GND", read.Open[1].Station)
	assert.True(t, read.Open[1].Since.Equal(at))

	other, err := store.Staffed(ctx, "CYYZ", contract.RoleTower)
	require.NoError(t, err)
	assert.Empty(t, other.Open, "each role has its own")
}
