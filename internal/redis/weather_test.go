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

func weatherStore(t *testing.T) *redisstore.WeatherStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewWeatherStore(client, 0)
}

func observation(station string, at time.Time, speed int) contract.Observation {
	return contract.Observation{
		Station: station, ObservedAt: at,
		Wind: contract.Wind{DirectionDeg: 200, SpeedKts: speed},
	}
}

// Every connected aircraft sends the whole world, so the same observation
// arrives many times and older files arrive after newer ones.
func TestOlderWeatherCannotReplaceNewer(t *testing.T) {
	store := weatherStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	newer, err := store.Record(t.Context(), observation("CYOW", now, 14))
	require.NoError(t, err)
	assert.True(t, newer)

	stale, err := store.Record(t.Context(), observation("CYOW", now.Add(-time.Hour), 30))
	require.NoError(t, err)
	assert.False(t, stale, "an hour-old report arriving late must not undo the current one")

	stored, found, err := store.Observed(t.Context(), "CYOW")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 14, stored.Wind.SpeedKts)

	// The same observation offered again is not newer, and that is the common
	// case rather than an error.
	repeat, err := store.Record(t.Context(), observation("CYOW", now, 14))
	require.NoError(t, err)
	assert.False(t, repeat)

	fresher, err := store.Record(t.Context(), observation("CYOW", now.Add(time.Hour), 9))
	require.NoError(t, err)
	assert.True(t, fresher)
	stored, _, err = store.Observed(t.Context(), "CYOW")
	require.NoError(t, err)
	assert.Equal(t, 9, stored.Wind.SpeedKts)
}

func TestStationsAreSeparateAndCaseInsensitive(t *testing.T) {
	store := weatherStore(t)
	now := time.Now().UTC()
	_, err := store.Record(t.Context(), observation("CYOW", now, 14))
	require.NoError(t, err)
	_, err = store.Record(t.Context(), observation("CYYZ", now, 22))
	require.NoError(t, err)

	ottawa, found, err := store.Observed(t.Context(), "cyow")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 14, ottawa.Wind.SpeedKts)

	toronto, _, err := store.Observed(t.Context(), "CYYZ")
	require.NoError(t, err)
	assert.Equal(t, 22, toronto.Wind.SpeedKts)
}

// A controller with no observation must say so, not read out a report it made up.
func TestAStationNobodyReportedIsAbsent(t *testing.T) {
	store := weatherStore(t)
	_, found, err := store.Observed(t.Context(), "EGLL")
	require.NoError(t, err)
	assert.False(t, found)
}
