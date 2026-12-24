package redis_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func TestSurveillancePictureIncludesParticipantsAndObservedTraffic(t *testing.T) {
	client, err := redisstore.Open(context.Background(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewSurveillancePictureStore(client, time.Minute)
	now := time.Now().UTC()
	picture := surveillance.Picture{
		FacilityID: "CYHM", Revision: 1, ObservedAt: now,
		Tracks: []surveillance.Track{
			{ID: "observed:abc", Class: contract.TrackParticipant, Callsign: "ACA1", LastSeen: now},
			{ID: "participant:flight-1", Class: contract.TrackParticipant, FlightID: "flight-1", Callsign: "TEST1", Connected: true, LastSeen: now},
		},
	}
	saved, err := store.SavePicture(context.Background(), picture)
	require.NoError(t, err)
	require.True(t, saved)

	pictures, err := store.Pictures(context.Background())
	require.NoError(t, err)
	require.Len(t, pictures, 1)
	require.Len(t, pictures[0].Tracks, 2)
	assert.Equal(t, contract.TrackParticipant, pictures[0].Tracks[0].Class)
	assert.Equal(t, contract.TrackParticipant, pictures[0].Tracks[1].Class)
	assert.True(t, pictures[0].Tracks[1].Connected)
}

func TestSurveillancePictureRejectsAnOlderHAWriter(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	firstInstance := redisstore.NewSurveillancePictureStore(client, time.Minute)
	secondInstance := redisstore.NewSurveillancePictureStore(client, time.Minute)
	now := time.Now().UTC()
	newer := surveillance.Picture{
		FacilityID: "CYYZ", Revision: 2, ObservedAt: now,
		Tracks: []surveillance.Track{{
			ID: "participant:new", Class: contract.TrackParticipant, FlightID: "new",
			Connected: true, LastSeen: now,
		}},
	}
	older := surveillance.Picture{
		FacilityID: "CYYZ", Revision: 1, ObservedAt: now.Add(-time.Second),
		Tracks: []surveillance.Track{{
			ID: "participant:old", Class: contract.TrackParticipant, FlightID: "old",
			Connected: true, LastSeen: now.Add(-time.Second),
		}},
	}

	saved, err := secondInstance.SavePicture(t.Context(), newer)
	require.NoError(t, err)
	require.True(t, saved)
	saved, err = firstInstance.SavePicture(t.Context(), older)
	require.NoError(t, err)
	assert.False(t, saved, "a slower instance must lose to a newer revision")

	got, found, err := firstInstance.Picture(t.Context(), "CYYZ")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, uint64(2), got.Revision)
	require.Len(t, got.Tracks, 1)
	assert.Equal(t, "participant:new", got.Tracks[0].ID)
}
