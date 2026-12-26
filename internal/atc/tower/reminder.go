package tower

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A reminder waits in line for the channel like everything else, and on a busy
// one the pilot has often read back before it is reached. Nothing can be taken out
// of the line. So a reminder stands for only a few seconds
// (contract.Transmission.StaleAt). One reached later is dropped, and this position
// looks again: a pilot who has read back hears nothing, and one who has not is
// reminded from the first one's place in line (contract.Transmission.OwedSince).

const (
	// reminderStands is how long a reminder may be said after it was decided:
	// long enough for a channel that is free, and less than a readback takes to
	// be made and understood.
	reminderStands = 10 * time.Second
	// reminderLostAfter is how long word of a reminder is waited for before
	// another is decided without it. One still in line then is out of date, so the
	// two are never both said.
	reminderLostAfter = 4 * time.Minute
)

const (
	eventReminderDecided = "tower.reminder_decided"
	eventReminderSettled = "tower.reminder_settled"
)

// Reminder is the last reminder decided about the clearance.
type Reminder struct {
	ID string `json:"id"`
	// For is the transmission it asks the pilot to read back.
	For string    `json:"for"`
	At  time.Time `json:"at"`
	// Since is when the first of the run it belongs to was decided, which is the
	// run's place in line.
	Since time.Time `json:"since"`
	// Unsaid is one dropped before it was said, and so still owed.
	Unsaid bool `json:"unsaid,omitempty"`
}

// reminderSettled is what became of a reminder.
type reminderSettled struct {
	ID     string `json:"id"`
	Unsaid bool   `json:"unsaid,omitempty"`
}

// remind asks for the readback of the clearance, whose window has closed, unless the
// last time it did is still in line.
func remind(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	owed, now := *state.Clearance, input.Since()
	next := Reminder{ID: input.TransmissionID(), For: owed.ID, At: now, Since: now}
	last := state.Reminding
	again := last != nil && last.For == owed.ID && last.Unsaid
	if again {
		next.Since = last.Since
	} else {
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: owed.ID})
	}
	if state.reminderInLine(now) {
		return rec.Silent("tower_reminder_waiting_for_the_channel", readbacks.Arm(owed.ID, now))
	}
	if owed.Reminders >= maxReadbackReminders {
		// The clearance stands and the runway stays theirs until it expires
		// or they use it.
		return rec.Silent("tower_readback_unacknowledged")
	}
	rec.Add(eventReminderDecided, next)
	outcome, err := rec.speak(input, contract.CategoryClearance,
		verifyReadbackWords(input.Flight.Callsign, owed.Words()), readbacks.Arm(owed.ID, now))
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now.Add(reminderStands)
	if next.Since.Before(now) {
		outcome.Transmission.OwedSince = next.Since
	}
	return outcome, nil
}

// reminderResult is word of a reminder. It reports whether the result was one's.
func reminderResult(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	result, last := *input.Delivery, state.Reminding
	if last == nil || last.Unsaid || last.ID != result.TransmissionID {
		return contract.Outcome{}, false, nil
	}
	unsaid := !result.Delivered && result.Reason == contract.DeliveryStale
	rec.Add(eventReminderSettled, reminderSettled{ID: last.ID, Unsaid: unsaid})
	if state.Clearance.awaited() != last.For {
		outcome, err := rec.Silent("tower_reminder_no_longer_owed")
		return outcome, true, err
	}
	clock := readbacks.Arm(last.For, input.Since())
	if unsaid {
		// Looked at again at once, from the timer: it says whether the pilot is
		// answering and whether they are still on the channel, and this does not.
		clock.Deadline = input.Since()
	}
	outcome, err := rec.Silent("tower_reminder_settled", clock)
	return outcome, true, err
}

// reminderInLine reports a reminder about the clearance that nothing has been heard
// of yet.
func (s *State) reminderInLine(now time.Time) bool {
	last := s.Reminding
	return last != nil && s.Clearance != nil && last.For == s.Clearance.ID && !last.Unsaid && now.Sub(last.At) < reminderLostAfter
}

// reminderSettled records what became of a reminder. One dropped unsaid does not
// count as a reminder given.
func (s *State) reminderSettled(settled reminderSettled) {
	if s.Reminding == nil || s.Reminding.ID != settled.ID || s.Reminding.Unsaid {
		return
	}
	if !settled.Unsaid {
		s.Reminding = nil
		return
	}
	reminder := *s.Reminding
	reminder.Unsaid = true
	s.Reminding = &reminder
	if s.Clearance != nil && s.Clearance.ID == reminder.For && s.Clearance.Reminders > 0 {
		s.Clearance.Reminders--
	}
}
