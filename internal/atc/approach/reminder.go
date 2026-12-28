package approach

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
	eventReminderDecided = "approach.reminder_decided"
	eventReminderSettled = "approach.reminder_settled"
)

// Reminder is the last reminder decided about the approach clearance.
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
	// Marker is one decided only to learn when the line reaches it
	// (result_missing.go).
	Marker bool `json:"marker,omitempty"`
}

// reminderSettled is what became of a reminder.
type reminderSettled struct {
	ID     string `json:"id"`
	Unsaid bool   `json:"unsaid,omitempty"`
}

// remind asks for the readback of the approach clearance, whose window has closed, unless the
// last time it did is still in line.
func remind(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	owed, now := *state.Approach, input.Since()
	next := Reminder{ID: input.TransmissionID(), For: owed.ID, At: now, Since: now}
	if state.reminderInLine(now) {
		return rec.Silent("approach_reminder_waiting_for_the_channel", readbacks.Arm(owed.ID, now))
	}
	if last := state.Reminding; last != nil && last.For == owed.ID && last.Unsaid {
		next.Since = last.Since
	}
	rec.Add(eventReminderDecided, next)
	rec.Add(eventReadbackOverdue, readbackOverdue{ID: owed.ID})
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
	unsaid := !result.Delivered && (last.Marker || result.Reason == contract.DeliveryStale)
	rec.Add(eventReminderSettled, reminderSettled{ID: last.ID, Unsaid: unsaid})
	if state.Approach.awaited() != last.For {
		outcome, err := rec.Silent("approach_reminder_no_longer_owed")
		return outcome, true, err
	}
	clock := readbacks.Arm(last.For, input.Since())
	switch {
	case unsaid && last.Marker:
		// The clearance may have gone out just ahead of the marker, so its result is
		// given the time it takes to play.
		clock.Deadline = clock.Deadline.Add(contract.SayingFor(state.Approach.Text))
	case unsaid:
		// Looked at again at once, from the timer: it says whether the pilot is
		// answering and whether they are still on the channel, and this does not.
		clock.Deadline = input.Since()
	}
	outcome, err := rec.Silent("approach_reminder_settled", clock)
	return outcome, true, err
}

// reminderInLine reports a reminder about the approach clearance that nothing has been heard
// of yet.
func (s *State) reminderInLine(now time.Time) bool {
	last := s.Reminding
	return last != nil && s.Approach != nil && last.For == s.Approach.ID && !last.Unsaid && now.Sub(last.At) < reminderLostAfter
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
	if !reminder.Marker && s.Approach != nil && s.Approach.ID == reminder.For && s.Approach.Reminders > 0 {
		s.Approach.Reminders--
	}
}
