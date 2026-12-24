package delivery

import (
	"time"
)

// What a transmission meant, kept until the radio says whether it arrived.
//
// A clearance the aircraft never received was already withdrawn: that is where
// semantic state stopped being optimistic, and it stopped there. Everything
// else this controller says commits the moment it is spoken.
//
// Four things went wrong because of it, and all four are the same mistake. The
// handoff marked the aircraft as Ground's and told Ground so, whether or not the
// pilot ever heard the frequency. A squawk query spent the one prompt this
// controller allows itself on a question nobody was asked. A readback reminder
// spent one of two on a reminder nobody heard. And a correction — a clearance
// the aircraft already had, said again because the readback was wrong — was
// withdrawn wholesale when the correction failed, so a pilot who had a clearance
// and misread one digit of it ended up with no clearance at all.
//
// So every transmission that changes something records what it changed, and the
// delivery result either confirms it or puts it back. The undo is in the
// reducer rather than the handler, which is what makes it replayable: the same
// failure arriving twice compensates once.

// pendingKind is what a transmission meant, which is what decides how its
// failure is undone. Two transmissions can carry the same words and mean
// different things — a clearance and the correction of one are the same
// sentence — and only the kind tells them apart afterwards.
type pendingKind string

const (
	// pendingClearance is the first clearance this aircraft was given. Failure
	// withdraws it: they were never cleared.
	pendingClearance pendingKind = "clearance"
	// pendingReplacement is a clearance that replaced one the aircraft already
	// held — a correction after a wrong readback, or an amendment. Failure
	// restores what they had, because they still have it. Withdrawing instead
	// takes away a clearance the pilot heard, read back and wrote down.
	pendingReplacement pendingKind = "replacement"
	// pendingHandoff is "contact Ground". Failure keeps the aircraft here: a
	// pilot who never heard the frequency is still on this one.
	pendingHandoff pendingKind = "handoff"
	// pendingSquawkQuery and pendingReminder are questions with budgets.
	// Failure gives the budget back, because a question nobody was asked is not
	// a question that was asked.
	pendingSquawkQuery pendingKind = "squawk_query"
	pendingReminder    pendingKind = "reminder"
	// pendingReadbackPrompt is a repeat or a request for a missing readback
	// element. It changes no semantic state, but its delivery is the boundary
	// from which the pilot's response window starts.
	pendingReadbackPrompt pendingKind = "readback_prompt"
)

// Pending is one transmission whose effect is not yet safe.
//
// Previous is what to put back when a replacement fails: the whole clearance,
// because restoring it means restoring what the aircraft is cleared to do and
// not merely that it is cleared to something.
type Pending struct {
	ID       string      `json:"id"`
	Kind     pendingKind `json:"kind"`
	At       time.Time   `json:"at"`
	Previous *Clearance  `json:"previous,omitempty"`
}

// maxPending bounds what is remembered.
//
// A delivery result comes back for every transmission, so this only grows when
// results stop arriving — a console with no transmission component, or one
// whose results are lost. Four is more than can be outstanding in an ordinary
// exchange: a clearance, its correction, a reminder and a query is already an
// unusual turn. Beyond it the oldest is forgotten, which loses the ability to
// compensate a transmission nobody ever reported on. That is the right thing to
// lose, because the alternative is state that grows without bound.
const maxPending = 4

// awaiting records a transmission whose effect has to survive until the radio
// reports on it.
func (s *State) awaiting(entry Pending) {
	for i, existing := range s.Pending {
		if existing.ID == entry.ID {
			// The same turn committed twice. Recovery republishes an outcome
			// rather than producing a second one, so this is the ordinary case
			// and not a collision.
			s.Pending[i] = entry
			return
		}
	}
	s.Pending = append(s.Pending, entry)
	if len(s.Pending) > maxPending {
		s.Pending = s.Pending[len(s.Pending)-maxPending:]
	}
}

// pending is what a transmission meant, without settling it. The handler reads;
// only the reducer changes anything.
func (s *State) pending(id string) (Pending, bool) {
	for _, entry := range s.Pending {
		if entry.ID == id {
			return entry, true
		}
	}
	return Pending{}, false
}

// settled takes a transmission off the list and says what it was.
func (s *State) settled(id string) (Pending, bool) {
	for i, entry := range s.Pending {
		if entry.ID != id {
			continue
		}
		s.Pending = append(s.Pending[:i], s.Pending[i+1:]...)
		return entry, true
	}
	return Pending{}, false
}

// compensate undoes a transmission the aircraft never received.
//
// Each kind puts back exactly what its own transmission changed and nothing
// else. It runs in the reducer, so a delivery result that arrives twice — which
// every stream here allows — compensates once: the second one finds nothing
// pending and does nothing.
func (s *State) compensate(entry Pending) {
	switch entry.Kind {
	case pendingClearance:
		if s.Clearance != nil && s.Clearance.ID == entry.ID {
			// They were never cleared, and everything this controller believed
			// because of the clearance goes with it.
			s.Clearance = nil
			s.HandedToGround = false
			s.SquawkConfirmed = false
			s.SquawkPrompts = 0
		}

	case pendingReplacement:
		if s.Clearance != nil && s.Clearance.ID == entry.ID && entry.Previous != nil {
			// The aircraft still holds what it held before. Putting it back is
			// the whole compensation: the correction was never received, so
			// nothing about the earlier clearance changed.
			previous := *entry.Previous
			s.Clearance = &previous
		}

	case pendingHandoff:
		// A pilot who never heard "contact Ground" is still on this frequency.
		s.HandedToGround = false

	case pendingSquawkQuery:
		if s.SquawkPrompts > 0 {
			s.SquawkPrompts--
		}

	case pendingReminder:
		if s.Clearance != nil && s.Clearance.Reminders > 0 {
			s.Clearance.Reminders--
		}
	}
}
