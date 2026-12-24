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

func levelStore(t *testing.T) *redisstore.LevelStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewLevelStore(client)
}

func assigned(flight string, feet int, at time.Time) contract.LevelAssignment {
	return contract.LevelAssignment{
		FlightID: flight, AltitudeFt: feet, Role: contract.RoleCenter, Station: "CZYZ_CTR",
		At: at, Until: at.Add(time.Hour),
	}
}

// What one position assigned is what another reads.
func TestALevelAssignedIsALevelEveryPositionCanRead(t *testing.T) {
	store := levelStore(t)
	_, found, err := store.Assigned(t.Context(), "ac21")
	require.NoError(t, err)
	assert.False(t, found)

	now := time.Now()
	require.NoError(t, store.Assign(t.Context(), assigned("ac21", 40000, now)))
	standing, found, err := store.Assigned(t.Context(), "ac21")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 40000, standing.AltitudeFt)
	assert.Equal(t, "CZYZ_CTR", standing.Station)
}

// The later assignment is the one the aircraft is flying, whichever console
// writes last.
func TestAnOlderAssignmentNeverReplacesANewerOne(t *testing.T) {
	store := levelStore(t)
	now := time.Now()
	require.NoError(t, store.Assign(t.Context(), assigned("dal114", 38000, now)))
	require.NoError(t, store.Assign(t.Context(), assigned("dal114", 40000, now.Add(-time.Minute))))

	standing, _, err := store.Assigned(t.Context(), "dal114")
	require.NoError(t, err)
	assert.Equal(t, 38000, standing.AltitudeFt)

	require.NoError(t, store.Assign(t.Context(), assigned("dal114", 40000, now.Add(time.Minute))))
	standing, _, err = store.Assigned(t.Context(), "dal114")
	require.NoError(t, err)
	assert.Equal(t, 40000, standing.AltitudeFt)
}

// A replayed flight assigns at times long past. The record still lasts as long
// as it says, measured from when it was assigned.
func TestAnAssignmentInThePastStillLastsItsLifetime(t *testing.T) {
	store := levelStore(t)
	past := time.Date(2026, 10, 5, 14, 30, 0, 0, time.UTC)
	require.NoError(t, store.Assign(t.Context(), assigned("ac22", 36000, past)))
	_, found, err := store.Assigned(t.Context(), "ac22")
	require.NoError(t, err)
	assert.True(t, found)
}

func TestAnAssignmentWithoutAnExpiryIsRefused(t *testing.T) {
	store := levelStore(t)
	bad := assigned("ac23", 36000, time.Now())
	bad.Until = bad.At
	assert.Error(t, store.Assign(t.Context(), bad))
}
