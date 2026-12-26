package surveillance_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

type pictures struct {
	picture surveillance.Picture
	found   bool
	err     error
}

func (p *pictures) Picture(context.Context, string) (surveillance.Picture, bool, error) {
	return p.picture, p.found, p.err
}

func subject() surveillance.Subject {
	return surveillance.Subject{
		FlightID: "flight-a", ObservedAt: time.Now(),
		Ownship: contract.AircraftState{LatitudeDeg: 43.67, LongitudeDeg: -79.63, OnGround: true},
	}
}

// A missing picture still leaves the aircraft itself in the view, and only a
// picture that could not be read is an error for the caller to log.
func TestTheAircraftReachesTheControllerWithNoPicture(t *testing.T) {
	for name, testcase := range map[string]struct {
		source  surveillance.PictureSource
		subject surveillance.Subject
		wantErr bool
	}{
		"no surveillance component": {
			source: nil, subject: subject(),
		},
		"the aircraft has no position": {
			source:  &pictures{},
			subject: surveillance.Subject{FlightID: "flight-a", ObservedAt: time.Now()},
		},
		"nobody has reported into the facility": {
			source: &pictures{found: false}, subject: subject(),
		},
		"the picture could not be read": {
			source: &pictures{err: errors.New("redis is down")}, subject: subject(), wantErr: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			view, err := surveillance.Around(t.Context(), testcase.source, testcase.subject)
			if testcase.wantErr {
				require.Error(t, err, "the caller still gets to log what broke")
			} else {
				require.NoError(t, err)
			}

			assert.Empty(t, view.Tracks)
			assert.Equal(t, testcase.subject.Ownship, view.Ownship)
		})
	}
}

func TestAPictureArrivesWithoutTheFlightsOwnTrack(t *testing.T) {
	now := time.Now()
	source := pictures{found: true, picture: surveillance.Picture{
		FacilityID: "CYYZ", Revision: 4, ObservedAt: now.Add(time.Second),
		Tracks: []surveillance.Track{
			{ID: "participant:flight-a", FlightID: "flight-a"},
			{
				ID: "participant:flight-b", FlightID: "flight-b", Callsign: "ACA456",
				ObservedAt: now, Source: contract.SourceReported, Motion: contract.MotionMoving,
			},
		},
	}}

	view, err := surveillance.Around(t.Context(), &source, subject())
	require.NoError(t, err)

	require.Len(t, view.Tracks, 1, "a controller scanning for a conflict must not find its own aircraft")
	assert.Equal(t, "flight-b", view.Tracks[0].FlightID)
	assert.Equal(t, contract.SourceReported, view.Tracks[0].Source, "the evidence survives the trip")
	assert.Equal(t, contract.MotionMoving, view.Tracks[0].Motion)
	assert.Equal(t, now.Add(time.Second), view.ObservedAt, "the newer of the two observations")
}

// A picture assembled late calls everybody on it current, and the tracks on it
// say otherwise.
func TestTrafficOnALatePictureIsStale(t *testing.T) {
	now := time.Now()
	source := pictures{found: true, picture: surveillance.Picture{
		FacilityID: "CYYZ", Revision: 4, ObservedAt: now.Add(-40 * time.Second),
		Tracks: []surveillance.Track{
			{ID: "late", FlightID: "late", Class: contract.TrackParticipant, ObservedAt: now.Add(-48 * time.Second)},
			{ID: "recent", FlightID: "recent", Class: contract.TrackParticipant, ObservedAt: now.Add(-10 * time.Second)},
		},
	}}
	fresh, waited := subject(), subject()
	fresh.ObservedAt = now
	waited.ObservedAt, waited.Now = now.Add(-40*time.Second), now
	for name, of := range map[string]surveillance.Subject{
		"beside a fresh report of its own": fresh, "with everything late but the clock": waited,
	} {
		t.Run(name, func(t *testing.T) {
			view, err := surveillance.Around(t.Context(), &source, of)
			require.NoError(t, err)
			require.Len(t, view.Tracks, 2)
			assert.Equal(t, contract.TrackStaleParticipant, view.Tracks[0].Class)
			assert.Equal(t, contract.TrackParticipant, view.Tracks[1].Class)
		})
	}
}
