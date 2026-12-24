package dashboard_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

func TestSnapshotShowsParticipantsAndNonParticipants(t *testing.T) {
	now := time.Now().UTC()
	envelope, err := event.New("input-1", event.TypeControllerInput, now, map[string]string{"text": "radio check"})
	require.NoError(t, err)
	flow := &fakeFlow{recent: []event.FlowRecord{{EntryID: "1-0", Stream: "controller-input-ground", Event: envelope}}}
	pictures := fakePictures{pictures: []surveillance.Picture{{
		FacilityID: "CYHM", Revision: 1, ObservedAt: now,
		Tracks: []surveillance.Track{
			{ID: "participant:f1", Class: contract.TrackParticipant, FlightID: "f1", Connected: true, LastSeen: now},
			{ID: "observed:a", Class: contract.TrackNonParticipant, LastSeen: now},
		},
	}}}
	dash, err := dashboard.New(flow, &pictures, dashboard.Config{Instance: "console-1", Roles: []contract.Role{contract.RoleGround}})
	require.NoError(t, err)

	snapshot, err := dash.Snapshot(t.Context(), dashboard.RecentFlowLimit)
	require.NoError(t, err)
	assert.Equal(t, 1, snapshot.Counts.ConnectedParticipants)
	assert.Equal(t, 1, snapshot.Counts.NonParticipants)
	assert.Equal(t, "1-0", snapshot.FlowCursor)
	assert.Contains(t, snapshot.EventTypes, event.TypeControllerInput)
	assert.Contains(t, snapshot.EventTypes, event.TypeTurnCompleted)
}

// A follower starts after the newest entry a snapshot carried, and from the
// very beginning when it carried none.
func TestTheJournalIsFollowedFromTheSnapshot(t *testing.T) {
	assert.Equal(t, "1-0", dashboard.FollowFrom(dashboard.Snapshot{FlowCursor: "1-0"}))
	assert.Equal(t, "0-0", dashboard.FollowFrom(dashboard.Snapshot{}))
}

// Only a track changing moves the picture; every other journal entry leaves
// the snapshot a follower holds as it was.
func TestOnlyATrackChangeMovesThePicture(t *testing.T) {
	moved, err := event.New("w-1", event.TypeWorldTrackChanged, time.Now(), map[string]string{})
	require.NoError(t, err)
	said, err := event.New("s-1", event.TypeTurnCompleted, time.Now(), map[string]string{})
	require.NoError(t, err)
	assert.False(t, dashboard.MovesThePicture([]event.FlowRecord{{Event: said}}))
	assert.True(t, dashboard.MovesThePicture([]event.FlowRecord{{Event: said}, {Event: moved}}))
}

type fakePictures struct{ pictures []surveillance.Picture }

func (f *fakePictures) SavePicture(context.Context, surveillance.Picture) (bool, error) {
	return true, nil
}
func (f *fakePictures) Pictures(context.Context) ([]surveillance.Picture, error) {
	return f.pictures, nil
}

type fakeFlow struct {
	mu     sync.Mutex
	recent []event.FlowRecord
	follow []event.FlowRecord
	after  []string
}

func (f *fakeFlow) RecentFlow(context.Context, int64) ([]event.FlowRecord, error) {
	return f.recent, nil
}
func (f *fakeFlow) ReadFlow(ctx context.Context, after string, _ int64, _ time.Duration) ([]event.FlowRecord, error) {
	f.mu.Lock()
	f.after = append(f.after, after)
	if len(f.follow) > 0 {
		out := f.follow
		f.follow = nil
		f.mu.Unlock()
		return out, nil
	}
	f.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}
