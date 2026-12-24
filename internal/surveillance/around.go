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
// It is one function because both paths into a controller need the same answer.
// A role told about traffic when a pilot speaks and told nothing when the same
// aeroplane moves would hold two beliefs about one sky, and the second one
// would look like a clear surface.
//
// The picture is the area the aircraft is in, which holds every reporter within
// reach of it (area.go) — not the picture filed under its nearest
// airport, which into Incheon was RK52's and held nothing Approach needed.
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
	for _, track := range picture.Tracks {
		if track.FlightID == subject.FlightID {
			continue
		}
		view.Tracks = append(view.Tracks, track.Track)
	}
	return view, nil
}
