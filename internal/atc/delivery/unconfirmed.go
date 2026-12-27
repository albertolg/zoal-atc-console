package delivery

import (
	"time"
)

// What a transmission meant, kept until the radio says whether it arrived.
//
// Every transmission that changes state records what it changed, and the
// delivery result either confirms it or undoes it. The undo is in the reducer,
// so it can be replayed and a result arriving twice compensates once.

// pendingKind is what a transmission meant, which decides how its failure is
// undone. The words alone cannot tell a clearance from a repeat of one.
type pendingKind string

const (
	// pendingClearance is the first clearance this aircraft was given. Failure
	// withdraws it.
	pendingClearance pendingKind = "clearance"
	// pendingReplacement is a clearance that replaced one the aircraft already
	// held: a correction or an amendment. Failure restores the earlier one,
	// which the aircraft still has.
	pendingReplacement pendingKind = "replacement"
	// pendingHandoff is "contact Ground". Failure keeps the aircraft here,
	// because the pilot is still on this frequency.
	pendingHandoff pendingKind = "handoff"
	// pendingSquawkQuery and pendingReminder are prompts with a limited count.
	// Failure gives the count back.
	pendingSquawkQuery pendingKind = "squawk_query"
	pendingReminder    pendingKind = "reminder"
	// pendingReadbackPrompt is a repeat or a request for a missing readback
	// element. It changes no state, but the pilot's response window starts when
	// it is delivered.
	pendingReadbackPrompt pendingKind = "readback_prompt"
	// pendingMarker is put in line to learn when the line reaches it, and is
	// never said (result_missing.go).
	pendingMarker pendingKind = "marker"
)

// Pending is one transmission whose effect is not yet confirmed. Previous is
// the whole clearance to restore when a replacement fails.
type Pending struct {
	ID       string      `json:"id"`
	Kind     pendingKind `json:"kind"`
	At       time.Time   `json:"at"`
	Previous *Clearance  `json:"previous,omitempty"`
	// For is the clearance a reminder asks the pilot to read back, or a marker is
	// in line behind.
	For string `json:"for,omitempty"`
}

// maxPending bounds what is remembered. The list only grows when delivery
// results stop arriving, and four is more than an ordinary exchange has
// outstanding. Beyond it the oldest is dropped and can no longer be undone.
const maxPending = 4

// awaiting records a transmission until the radio reports on it.
func (s *State) awaiting(entry Pending) {
	for i, existing := range s.Pending {
		if existing.ID == entry.ID {
			// Recovery can republish the same outcome, so a repeated ID is the
			// same entry.
			s.Pending[i] = entry
			return
		}
	}
	s.Pending = append(s.Pending, entry)
	if len(s.Pending) > maxPending {
		s.Pending = s.Pending[len(s.Pending)-maxPending:]
	}
}

// pending is what a transmission meant, without removing it from the list.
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

// compensate undoes a transmission the aircraft never received. Each kind
// restores only what its own transmission changed. It runs in the reducer after
// the entry is settled, so a duplicate delivery result finds nothing pending.
func (s *State) compensate(entry Pending, unsaid bool) {
	switch entry.Kind {
	case pendingClearance:
		if s.Clearance != nil && s.Clearance.ID == entry.ID {
			// They were never cleared, so everything that depended on it goes too.
			s.Clearance = nil
			s.HandedToGround = false
			s.SquawkConfirmed = false
			s.SquawkPrompts = 0
		}

	case pendingReplacement:
		if s.Clearance != nil && s.Clearance.ID == entry.ID && entry.Previous != nil {
			// The aircraft still holds the earlier clearance.
			previous := *entry.Previous
			s.Clearance = &previous
		}

	case pendingHandoff:
		// The pilot is still on this frequency.
		s.HandedToGround = false

	case pendingSquawkQuery:
		if s.SquawkPrompts > 0 {
			s.SquawkPrompts--
		}

	case pendingReminder:
		// One that repeated a clearance not known to have been heard counts even
		// where the cockpit could not play it, or it would be said without end.
		if s.Clearance != nil && s.Clearance.Reminders > 0 && (unsaid || s.Clearance.Heard) {
			s.Clearance.Reminders--
		}
	}
}
