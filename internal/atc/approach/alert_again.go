package approach

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An alert the cockpit did not play.
//
// The pilot does not know of it, and the danger is still there, so it is decided again
// from where the aircraft are now (FAA JO 7110.65 2-1-6). A safety alert skips the line
// and does not wait for the channel to be clear. One given again does neither: this
// cockpit may play nothing at all, and the others can hear. It is said in turn, as an
// ordinary instruction or as advice.

// alertedAgainAfter is how long the next alert waits after the second that did not
// play. The words take five seconds and twelve at most, so one cockpit usually takes a
// sixth of the channel. Traffic is alerted 40 seconds ahead, and so is the ground: with
// less than that between two, one falls inside it.
const alertedAgainAfter = 30 * time.Second

// unplayedAlert is an urgent alert for traffic the cockpit did not play, when it was
// last decided, and whether that was more than once.
type unplayedAlert struct {
	TrackID string `json:"trackId"`
	// At has a name of its own because the search of a flight's states keeps it apart
	// from other times by that (test/exploration/key.go).
	At    time.Time `json:"alertUnplayedAt"`
	Twice bool      `json:"twice,omitempty"`
}

func (s *State) unplayedFor(trackID string) int {
	return slices.IndexFunc(s.UnplayedAlerts, func(a unplayedAlert) bool { return a.TrackID == trackID })
}

// alertAgain is whether an alert for this traffic would be one given again, and whether
// it may be given now: at once after the first that did not play, and then every
// alertedAgainAfter.
func (s *State) alertAgain(trackID string, at time.Time) (again, due bool) {
	last := s.unplayedFor(trackID)
	if last < 0 {
		return false, true
	}
	unplayed := s.UnplayedAlerts[last]
	return true, !unplayed.Twice || at.Sub(unplayed.At) >= alertedAgainAfter
}

// alertUnplayed notes an urgent alert that did not play. The encounter goes on, so it
// stays among those alerted, and is over when it would have been (alertsEnded).
func (s *State) alertUnplayed(decision radarDecision) {
	track := decision.UrgentTrack
	s.UrgentTracks = slices.DeleteFunc(slices.Clone(s.UrgentTracks), func(id string) bool { return id == track })
	if s.ClimbedAt.Equal(decision.At) {
		s.ClimbedAt = decision.Before.ClimbedAt
	}
	last := s.unplayedFor(track)
	s.UnplayedAlerts = slices.Clone(s.UnplayedAlerts)
	if last < 0 {
		s.UnplayedAlerts = append(s.UnplayedAlerts, unplayedAlert{TrackID: track, At: decision.At})
		return
	}
	s.UnplayedAlerts[last].At, s.UnplayedAlerts[last].Twice = decision.At, true
}

// alertPlayed forgets those for traffic the pilot has now heard of, or is clear of.
func (s *State) alertPlayed(trackID string) {
	s.UnplayedAlerts = slices.DeleteFunc(slices.Clone(s.UnplayedAlerts), func(a unplayedAlert) bool { return a.TrackID == trackID })
}

// alertCategory is what an alert is said as.
func alertCategory(again, instructs bool) contract.TransmissionCategory {
	switch {
	case !again:
		return contract.CategorySafetyAlert
	case instructs:
		return contract.CategoryInstruction
	}
	return contract.CategoryAdvisory
}

// inTurn takes the place ahead of routine calls from an alert given again.
func inTurn(again bool, outcome contract.Outcome) contract.Outcome {
	if again && outcome.Transmission != nil {
		outcome.Transmission.Separates = false
	}
	return outcome
}
