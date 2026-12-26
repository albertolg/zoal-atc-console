package surveillance

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Subject is the flight a traffic picture is assembled for.
type Subject struct {
	FlightID   string
	ObservedAt time.Time
	Ownship    contract.AircraftState
	// Now is what the traffic's age is judged against, on the clock the reports
	// are dated by. Zero is the newest time the aircraft and its picture give.
	Now time.Time
}

// PictureSource reads one area's picture. It is read-only because the
// components that reason from the world only read, and should not be handed
// the ability to write any picture.
type PictureSource interface {
	Picture(ctx context.Context, facilityID string) (Picture, bool, error)
}

// Around assembles what a controller sees for one flight: that aircraft's own
// geometry, and the traffic around it with its own track removed.
//
// Both paths into a controller, a pilot speaking and an aircraft moving, use
// it, so a role never holds two different pictures of the same traffic.
//
// The picture is the area the aircraft is in, which holds every reporter within
// reach of it (area.go).
//
// A track no report has renewed for DefaultParticipantFreshness is stale here
// whatever it was when the picture was assembled, because the picture may be
// late itself.
//
// With no picture the view still carries the aircraft itself. The returned
// error is a picture that could not be read, for a caller that wants to log it;
// the view is safe to use either way.
func Around(ctx context.Context, pictures PictureSource, subject Subject) (contract.WorldView, error) {
	view := contract.WorldView{ObservedAt: subject.ObservedAt, Ownship: subject.Ownship}
	ownshipPosition := subject.Ownship.Position()
	if pictures == nil || !ownshipPosition.Usable() {
		return view, nil
	}
	area := Cell(subject.Ownship.LatitudeDeg, subject.Ownship.LongitudeDeg)
	picture, found, err := pictures.Picture(ctx, area)
	if err != nil || !found {
		return view, err
	}

	if picture.ObservedAt.After(view.ObservedAt) {
		view.ObservedAt = picture.ObservedAt
	}
	now := view.ObservedAt
	if subject.Now.After(now) {
		now = subject.Now
	}
	for _, track := range picture.Tracks {
		if track.FlightID == subject.FlightID {
			continue
		}
		if track.Class == contract.TrackParticipant && track.Age(now) > DefaultParticipantFreshness {
			track.Class = contract.TrackStaleParticipant
		}
		view.Tracks = append(view.Tracks, track.Track)
	}
	return view, nil
}
