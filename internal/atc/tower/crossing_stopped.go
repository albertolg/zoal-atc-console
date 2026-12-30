package tower

import (
	"log/slog"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft that has stopped after it went on its crossing.
//
// It is past the hold line, where the runway is protected, so it keeps the runway for as
// long as it stands there, and nobody else has it meanwhile. That can only be seen from
// outside, so it is logged, once each time it stops.

// stoppedLoggedAfter is how long it stands before that.
const stoppedLoggedAfter = 2 * time.Minute

const eventCrossingStopped = "tower.crossing_stopped"

// CrossingStopped is since when such an aircraft has stood. Zero is one that moves again.
type CrossingStopped struct {
	Since  time.Time `json:"since,omitzero"`
	Logged bool      `json:"logged,omitempty"`
}

// watchStopped notes when an aircraft on its crossing stops and goes on, and logs one that
// has stood too long.
func watchStopped(rec *recorder, input contract.Input, crossing Crossing) {
	ownship, now := input.World.Ownship, input.Since()
	stopped := crossing.Stopped
	if ownship.GroundspeedKts > stoppedKts || !startedOff(crossing, ownship) {
		if stopped != nil {
			rec.Add(eventCrossingStopped, CrossingStopped{})
		}
		return
	}
	if stopped == nil {
		rec.Add(eventCrossingStopped, CrossingStopped{Since: now})
		return
	}
	if stopped.Logged || now.Sub(stopped.Since) < stoppedLoggedAfter {
		return
	}
	rec.Add(eventCrossingStopped, CrossingStopped{Since: stopped.Since, Logged: true})
	near, meters := nearestOnTheGround(input)
	slog.Default().Warn("aircraft on its crossing has stopped, and keeps the runway",
		"flight_id", input.Flight.ID, "callsign", input.Flight.Callsign, "station", input.Station.ID,
		"runway", crossing.Runway, "stopped_ms", now.Sub(stopped.Since).Milliseconds(),
		"latitude", ownship.LatitudeDeg, "longitude", ownship.LongitudeDeg,
		"nearest", near.Callsign, "nearest_meters", int(meters))
}

// nearestOnTheGround is the other aircraft on the ground nearest this one, which may be
// what it stopped for, and how far away it is.
func nearestOnTheGround(input contract.Input) (contract.Track, float64) {
	here := input.World.Ownship.Position()
	nearest, best := contract.Track{}, 0.0
	for _, track := range input.World.Tracks {
		if !track.OnGround || flightOf(track) == input.Flight.ID {
			continue
		}
		at := track.Position()
		if meters := at.SurfaceMeters(here); nearest.ID == "" || meters < best {
			nearest, best = track, meters
		}
	}
	return nearest, best
}

// applyStopped reduces this file's event. It reports false for any other.
func (s *State) applyStopped(event contract.DomainEvent) (bool, error) {
	if event.Kind != eventCrossingStopped {
		return false, nil
	}
	stopped, err := contract.DecodeEvent[CrossingStopped](contract.RoleTower, event)
	if err != nil || s.Crossing == nil {
		return true, err
	}
	s.Crossing.Stopped = nil
	if !stopped.Since.IsZero() {
		s.Crossing.Stopped = &stopped
	}
	return true, nil
}
