package departure

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An ordinary turn or level given for traffic is right only for a while. One
// still waiting for the channel after that is never said
// (Transmission.StaleAt), and the record is put back as it was before it, so
// the next report decides again from where the aircraft is.

const (
	// turnedFor is how long a heading for traffic is right from where the
	// aircraft has got to, and levelledFor a level.
	turnedFor   = 60 * time.Second
	levelledFor = 90 * time.Second
	// placeKeptFor is how long one decided again keeps the first one's place in
	// line. After that it is another encounter.
	placeKeptFor = 2 * levelledFor
	// mostUnheard bounds what is kept to go back to.
	mostUnheard = 4
)

const (
	eventSeparationDecided = "departure.separation_decided"
	eventSeparationUnsaid  = "departure.separation_unsaid"
)

// separationDecision is a turn or level for traffic with no word of it yet, and
// what it replaced.
type separationDecision struct {
	ID string `json:"id"`
	// Since is when the first of the run it belongs to was decided.
	Since      time.Time `json:"since"`
	TrackID    string    `json:"trackId"`
	Climb      *Climb    `json:"climb,omitempty"`
	Vector     *Vector   `json:"vector,omitempty"`
	VectorHeld bool      `json:"vectorHeld,omitempty"`
	WantedFt   int       `json:"wantedFt,omitempty"`
}

// separationUnsaid is one that went out of date unsaid, and the level the
// aircraft is left with, for the shared record.
type separationUnsaid struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
}

// separating records what a turn or level for traffic is about to replace.
func separating(rec *recorder, state State, input contract.Input, trackID string) {
	decision := separationDecision{
		ID: input.TransmissionID(), Since: input.Since(), TrackID: trackID,
		Climb: state.Climb, Vector: state.Vector, VectorHeld: state.VectorHeld, WantedFt: state.WantedFt,
	}
	if owed := state.SeparationOwed; !owed.IsZero() && input.Since().Sub(owed) < placeKeptFor {
		decision.Since = owed
	}
	rec.Add(eventSeparationDecided, decision)
}

// perishable marks an ordinary instruction as given for separation, with how
// long it stays right and its place in line. A safety alert is left as it is.
func perishable(state State, input contract.Input, outcome contract.Outcome, life time.Duration) contract.Outcome {
	outcome = contract.Separating(outcome)
	if said := outcome.Transmission; said != nil && said.Separates {
		said.StaleAt = input.Since().Add(life)
		if owed := state.SeparationOwed; !owed.IsZero() && input.Since().Sub(owed) < placeKeptFor {
			said.OwedSince = owed
		}
	}
	return outcome
}

// separationResult is word of a turn or level for traffic that went out of
// date. It reports whether the result was one's.
func separationResult(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	result := *input.Delivery
	at := slices.IndexFunc(state.Separations, func(d separationDecision) bool { return d.ID == result.TransmissionID })
	if at < 0 || result.Delivered || result.Reason != contract.DeliveryStale {
		return contract.Outcome{}, false, nil
	}
	after := state
	after.separationUnsaid(result.TransmissionID)
	level, _ := assignedLevel(after)
	rec.Add(eventSeparationUnsaid, separationUnsaid{ID: result.TransmissionID, AltitudeFt: level})
	timers := []contract.TimerChange{readbacks.Cancel(result.TransmissionID)}
	// What stands again is still to be read back where it was before.
	for _, id := range []string{after.Climb.awaited(), after.Vector.awaited()} {
		if id != "" && id != state.Climb.awaited() && id != state.Vector.awaited() &&
			!slices.ContainsFunc(timers, func(c contract.TimerChange) bool { return c.ID == contract.ReadbackTimerID(id) }) {
			timers = append(timers, readbacks.Arm(id, input.Since()))
		}
	}
	outcome, err := rec.Silent("departure_separation_not_delivered", timers...)
	return outcome, true, err
}

// separationDecided keeps a decision to go back to until word of it comes.
func (s *State) separationDecided(decision separationDecision) {
	kept := slices.Clone(s.Separations)
	if len(kept) >= mostUnheard {
		kept = kept[1:]
	}
	s.Separations = append(kept, decision)
	s.SeparationOwed = time.Time{}
}

// separationUnsaid puts back what a decision nobody heard replaced, where
// nothing newer has replaced it since, and leaves its traffic to be worked
// again.
func (s *State) separationUnsaid(id string) {
	at := slices.IndexFunc(s.Separations, func(d separationDecision) bool { return d.ID == id })
	if at < 0 {
		return
	}
	gone := s.Separations[at]
	s.Separations = slices.Delete(slices.Clone(s.Separations), at, at+1)
	if s.Climb != nil && s.Climb.ID == id {
		s.Climb, s.WantedFt = gone.Climb, gone.WantedFt
	}
	if s.Vector != nil && s.Vector.ID == id {
		s.Vector, s.VectorHeld = gone.Vector, gone.VectorHeld
	}
	for i := range s.Separations {
		// Decided while it was on record: taken back in turn, it would put it there
		// again.
		later := &s.Separations[i]
		if later.Climb != nil && later.Climb.ID == id {
			later.Climb, later.WantedFt = gone.Climb, gone.WantedFt
		}
		if later.Vector != nil && later.Vector.ID == id {
			later.Vector, later.VectorHeld = gone.Vector, gone.VectorHeld
		}
	}
	s.headingForgotten(id, gone.Vector, gone.VectorHeld)
	if !slices.Contains(s.UrgentTracks, gone.TrackID) {
		s.AlertedTracks = slices.DeleteFunc(slices.Clone(s.AlertedTracks), func(id string) bool { return id == gone.TrackID })
	}
	s.SeparationOwed = gone.Since
}

// separationHeard forgets a decision once it has been delivered or given up on,
// and marks what an earlier instruction put aside by one has had said of it.
func (s *State) separationHeard(result deliveryRecorded) {
	s.Separations = slices.DeleteFunc(slices.Clone(s.Separations), func(d separationDecision) bool {
		return d.ID == result.TransmissionID && (result.Delivered || result.Reason != contract.DeliveryStale)
	})
	if !result.Delivered {
		return
	}
	for i := range s.Separations {
		before := &s.Separations[i]
		if before.Climb != nil && before.Climb.ID == result.TransmissionID {
			heard := *before.Climb
			heard.Heard = true
			before.Climb = &heard
		}
		if before.Vector != nil && before.Vector.ID == result.TransmissionID {
			heard := *before.Vector
			heard.Heard = true
			before.Vector = &heard
		}
	}
}
