package tower

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The departure release.
//
// An IFR departure is the radar controller's from the moment it is airborne,
// so the tower does not let one go until that controller says it may (FAA JO
// 7110.65 4-3-4: released, hold for release, release times). At a field with
// its own Departure the release is a landline call this console has no reason
// to model. At a field with only a tower, the radar controller is the centre
// over it, working the field's Departure from its own channel, and the release
// is the one moment the tower and the centre agree on the aircraft before it
// is in the air: AC4418 left Thunder Bay with nobody above knowing it was
// coming.
//
// So the tower asks that seat before the takeoff clearance, and the pilot holds
// short meanwhile: "hold for release". The answer, or an answer that does not
// come, clears the aircraft. Silence is not a refusal: a seat that cannot be
// reached must not strand a departure at the hold line, which is the same rule
// the handoff protocol keeps.

const (
	coordinationReleaseRequest = "tower.release_request"
	coordinationReleased       = "departure.released"

	eventReleaseRequested = "tower.release_requested"
	eventReleaseGranted   = "tower.release_granted"

	timerReleaseDue = "tower.release_due"

	// releaseWindow is how long a release is waited for before the
	// departure is let go anyway.
	releaseWindow = 15 * time.Second
)

// Release is a departure release this position asked for.
type Release struct {
	ID      string    `json:"id"`
	Runway  string    `json:"runway"`
	Station string    `json:"station,omitempty"`
	At      time.Time `json:"at"`
	Granted bool      `json:"granted,omitempty"`
	// Reason is how it was granted: by the radar seat, or "unanswered".
	Reason string `json:"reason,omitempty"`
}

type releaseRequested struct {
	Release Release `json:"release"`
}

type releaseGranted struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

// releasingSeat is the radar seat a departure here needs a release from: the
// field's Departure where it is worked from a centre's channel, for an
// aircraft cleared IFR.
func (m *Module) releasingSeat(ctx context.Context, input contract.Input) (contract.StationView, bool) {
	if m.stations == nil || m.strips == nil {
		return contract.StationView{}, false
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found || !strip.IFR {
		return contract.StationView{}, false
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return contract.StationView{}, false
	}
	for _, station := range stations {
		if station.Role == contract.RoleDeparture && station.FrequencyHz != 0 &&
			(station.CombinedWith == contract.RoleCenter || station.CombinedWith == contract.RoleOceanic) {
			return station, true
		}
	}
	return contract.StationView{}, false
}

// holdForRelease is the gate in front of a takeoff clearance. held is true when
// the outcome is the pilot holding for the release rather than going.
func (m *Module) holdForRelease(ctx context.Context, rec *recorder, state State, input contract.Input,
	on pavement) (outcome contract.Outcome, held bool, err error) {

	seat, needed := m.releasingSeat(ctx, input)
	if !needed {
		return contract.Outcome{}, false, nil
	}
	callsign := input.Flight.Callsign
	if release := state.Release; release != nil && samePavement(release.Runway, on.spoken) {
		if release.Granted {
			return contract.Outcome{}, false, nil
		}
		if input.Since().Sub(release.At) < 2*releaseWindow {
			// Asked already, and not answered yet.
			outcome, err = rec.speak(input, contract.CategoryInstruction, holdForReleaseWords(callsign, on.spoken))
			return outcome, true, err
		}
	}
	release := Release{
		ID: input.EventID + ":release", Runway: on.spoken, Station: seat.ID, At: input.Since(),
	}
	rec.Add(eventReleaseRequested, releaseRequested{Release: release})
	rec.coordinateAt(coordinationReleaseRequest, contract.RoleDeparture, seat.ID, runwayCoordination{
		Runway: on.spoken, Callsign: callsign, RequestID: release.ID,
	})
	outcome, err = rec.speak(input, contract.CategoryInstruction, holdForReleaseWords(callsign, on.spoken),
		contract.TimerChange{ID: release.ID, Kind: timerReleaseDue, Deadline: input.Since().Add(releaseWindow)})
	return outcome, true, err
}

// releaseGiven is the radar seat's answer, or the release window running out: the
// departure goes.
func (m *Module) releaseGiven(ctx context.Context, rec *recorder, state State, input contract.Input, id, reason string) (contract.Outcome, error) {
	release := state.Release
	if release == nil || release.ID != id || release.Granted {
		return rec.Silent("tower_release_not_outstanding")
	}
	rec.Add(eventReleaseGranted, releaseGranted{ID: id, Reason: reason})
	if !input.OnFrequency() || !input.World.Ownship.OnGround {
		// Released, and the pilot is not here to hear it. The release stands
		// for their next call.
		return rec.Silent("tower_released_aircraft_not_here")
	}
	granted := state
	copied := *release
	copied.Granted = true
	granted.Release = &copied
	return m.departure(ctx, rec, granted, input, judgement{
		Intent: intentDepartureRequest, Slots: contract.Slots{"runway": release.Runway},
	})
}

// releaseAnswered reads the radar seat's answer to a release request.
func (m *Module) releaseAnswered(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	var answered runwayCoordination
	if json.Unmarshal(event.Payload, &answered) != nil || strings.TrimSpace(answered.RequestID) == "" {
		return rec.Silent("tower_release_unreadable")
	}
	return m.releaseGiven(ctx, rec, state, input, answered.RequestID, "released")
}

// applyRelease reduces this file's events. It reports false for any other.
func (s *State) applyRelease(event contract.DomainEvent) (bool, error) {
	switch event.Kind {
	case eventReleaseRequested:
		payload, err := contract.DecodeEvent[releaseRequested](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		release := payload.Release
		s.Release = &release
	case eventReleaseGranted:
		payload, err := contract.DecodeEvent[releaseGranted](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		if s.Release != nil && s.Release.ID == payload.ID {
			s.Release.Granted, s.Release.Reason = true, payload.Reason
		}
	default:
		return false, nil
	}
	return true, nil
}
