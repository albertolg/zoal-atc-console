package departure

import (
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A heading, a direct or "resume own navigation" the pilot never heard was never
// given. The heading before it stands again, unless something newer has replaced it,
// and what it was for is decided again. A turn for traffic goes back the same way with
// the rest of its decision (separation_unheard.go).

const eventHeadingUnheard = "departure.heading_unheard"

// headingBefore is what a heading with no word of it yet replaced.
type headingBefore struct {
	ID         string  `json:"id"`
	Vector     *Vector `json:"vector,omitempty"`
	VectorHeld bool    `json:"vectorHeld,omitempty"`
	// Spacing is the aircraft ahead the heading was for, where it was for one.
	Spacing string `json:"spacing,omitempty"`
	// Ended is "resume own navigation", which leaves no heading.
	Ended bool `json:"ended,omitempty"`
}

// keepHeading remembers the heading on record before a call replaces it.
func (s *State) keepHeading(id, spacing string, ended bool) {
	if id == "" || slices.ContainsFunc(s.Headings, func(h headingBefore) bool { return h.ID == id }) {
		return
	}
	kept := slices.Clone(s.Headings)
	if len(kept) >= mostUnheard {
		kept = kept[1:]
	}
	s.Headings = append(kept, headingBefore{ID: id, Vector: s.Vector, VectorHeld: s.VectorHeld, Spacing: spacing, Ended: ended})
}

// headingUnheard reports a call that changed the heading and was never heard, nor said
// again since.
func (s *State) headingUnheard(result contract.DeliveryResult) bool {
	saidAgain := s.Vector != nil && s.Vector.ID == result.TransmissionID && s.Vector.Heard
	if result.Delivered || saidAgain {
		return false
	}
	return slices.ContainsFunc(s.Headings, func(h headingBefore) bool { return h.ID == result.TransmissionID })
}

// headingUnsaid puts back the heading a call nobody heard replaced.
func (s *State) headingUnsaid(id string) {
	at := slices.IndexFunc(s.Headings, func(h headingBefore) bool { return h.ID == id })
	if at < 0 {
		return
	}
	gone := s.Headings[at]
	if gone.Spacing != "" {
		// Decided again while the one ahead is still being overtaken.
		s.SpacedTracks = slices.DeleteFunc(slices.Clone(s.SpacedTracks), func(track string) bool { return track == gone.Spacing })
	}
	if never := s.Vector; never != nil && never.ID == id {
		if gone.Vector == nil && never.Toward != "" && gone.Spacing == "" {
			// The turn its departure waits for is owed still (heldVector).
			gone.VectorHeld = true
		}
		s.Vector, s.VectorHeld = gone.Vector, gone.VectorHeld
	} else if never == nil && gone.Ended {
		s.Vector, s.VectorHeld = gone.Vector, gone.VectorHeld
	}
	s.headingForgotten(id, gone.Vector, gone.VectorHeld)
}

// headingForgotten takes a heading out of what is kept to go back to: decided while it
// was on record, a later one taken back in turn would put it there again.
func (s *State) headingForgotten(id string, before *Vector, held bool) {
	kept := make([]headingBefore, 0, len(s.Headings))
	after, ended := false, false
	for _, later := range s.Headings {
		if later.ID == id {
			after, ended = true, later.Ended
			continue
		}
		if later.Vector != nil && later.Vector.ID == id || after && ended && later.Vector == nil {
			later.Vector, later.VectorHeld = before, held
		}
		kept = append(kept, later)
	}
	s.Headings = kept
	s.Separations = slices.Clone(s.Separations)
	for i := range s.Separations {
		if later := &s.Separations[i]; later.Vector != nil && later.Vector.ID == id {
			later.Vector, later.VectorHeld = before, held
		}
	}
}

// headingHeard forgets what a heading replaced once it has been heard.
func (s *State) headingHeard(result deliveryRecorded) {
	if !result.Delivered {
		return
	}
	s.Headings = slices.DeleteFunc(slices.Clone(s.Headings), func(h headingBefore) bool { return h.ID == result.TransmissionID })
	for i := range s.Headings {
		if before := s.Headings[i].Vector; before != nil && before.ID == result.TransmissionID {
			heard := *before
			heard.Heard = true
			s.Headings[i].Vector = &heard
		}
	}
}

// headingResult records a heading that was never heard, and is the readback clocks to
// change: its own, and that of one still to be read back that stands again.
func headingResult(rec *recorder, state State, input contract.Input) ([]contract.TimerChange, bool) {
	if !state.headingUnheard(*input.Delivery) {
		return nil, false
	}
	id := input.Delivery.TransmissionID
	rec.Add(eventHeadingUnheard, vectorEnded{ID: id})
	timers := []contract.TimerChange{readbacks.Cancel(id)}
	after := state
	after.headingUnsaid(id)
	if again := after.Vector.awaited(); again != "" && again != state.Vector.awaited() && again != state.Climb.awaited() {
		timers = append(timers, readbacks.Arm(again, input.Since()))
	}
	return timers, true
}
