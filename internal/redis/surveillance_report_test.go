package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func worldStore(t *testing.T) *redisstore.SurveillanceReportStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewSurveillanceReportStore(client)
}

func TestWorldReporterRevisionIsAssignedWithTheAcceptedUpdate(t *testing.T) {
	store := worldStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	newer := surveillance.Report{
		FacilityID: "CYYZ",
		Participant: surveillance.Participant{
			FlightID: "flight-1", LatitudeDeg: 43.68, ObservedAt: now,
		},
	}

	revision, recorded, err := store.Record(t.Context(), newer, time.Minute)
	require.NoError(t, err)
	require.True(t, recorded)
	assert.Equal(t, uint64(1), revision)
	participants, err := store.Participants(t.Context(), "CYYZ", now, time.Minute)
	require.NoError(t, err)
	require.Len(t, participants, 1)
	assert.InDelta(t, 43.68, participants[0].LatitudeDeg, 1e-9)

	older := newer
	older.Participant.LatitudeDeg = 41.0
	older.Participant.ObservedAt = now.Add(-time.Second)
	rejectedRevision, recorded, err := store.Record(t.Context(), older, time.Minute)
	require.NoError(t, err)
	assert.False(t, recorded)
	assert.Equal(t, revision, rejectedRevision)
	participants, err = store.Participants(t.Context(), "CYYZ", now, time.Minute)
	require.NoError(t, err)
	assert.InDelta(t, 43.68, participants[0].LatitudeDeg, 1e-9, "the newer report stands")
}

// One console on any instance wins an area's rebuild in each interval.
func TestOneRebuildOfAnAreaPerInterval(t *testing.T) {
	store := worldStore(t)
	won, err := store.Due(t.Context(), "CYYZ", 300*time.Millisecond)
	require.NoError(t, err)
	assert.True(t, won)
	won, err = store.Due(t.Context(), "CYYZ", 300*time.Millisecond)
	require.NoError(t, err)
	assert.False(t, won, "the second within the interval")
	won, err = store.Due(t.Context(), "CYOW", 300*time.Millisecond)
	require.NoError(t, err)
	assert.True(t, won, "another area is its own")
	require.Eventually(t, func() bool {
		won, err := store.Due(t.Context(), "CYYZ", 300*time.Millisecond)
		return err == nil && won
	}, 2*time.Second, 50*time.Millisecond, "the next interval")
}

// A report goes into every area it is near in one call, each with its own
// revision, and an older one is refused in each.
func TestAReportIsFiledInEveryAreaAtOnce(t *testing.T) {
	store := worldStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	report := surveillance.Report{Participant: surveillance.Participant{
		FlightID: "flight-1", LatitudeDeg: 41.98, LongitudeDeg: -87.9, OnGround: true, ObservedAt: now,
	}}
	areas := []string{"N40W088", "N40W090", "N42W088"}

	filed, err := store.RecordIn(t.Context(), areas, report, time.Minute)
	require.NoError(t, err)
	require.Len(t, filed, len(areas))
	for i, filing := range filed {
		assert.Equal(t, areas[i], filing.Area)
		assert.True(t, filing.Recorded)
		assert.Equal(t, uint64(1), filing.Revision)
		participants, err := store.Participants(t.Context(), filing.Area, now, time.Minute)
		require.NoError(t, err)
		require.Len(t, participants, 1, filing.Area)
	}

	older := report
	older.Participant.ObservedAt = now.Add(-time.Second)
	filed, err = store.RecordIn(t.Context(), areas, older, time.Minute)
	require.NoError(t, err)
	require.Len(t, filed, len(areas))
	for _, filing := range filed {
		assert.False(t, filing.Recorded, filing.Area)
		assert.Equal(t, uint64(1), filing.Revision)
	}

	_, err = store.RecordIn(t.Context(), []string{"N40W088", " "}, report, time.Minute)
	require.Error(t, err, "an area with no name")
}
