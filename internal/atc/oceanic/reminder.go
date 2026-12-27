package oceanic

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
//
// A level with no delivery result may be lost, or may still be in line, and this
// position is not told which. The line answers that: what is put in it after the
// call is reached after the call. So the first reminder about a level not known to
// have played is a marker, out of date from the start. It is never said, and word
// that it was dropped is word that the call has had its turn. With no result after
// that the level is said again. That it was not heard is never assumed: said again
// it is the same level, which a pilot who has it already is flying.

const (
	// reminderStands is how long a reminder may be said after it was decided:
	// long enough for a channel that is free, and less than a readback takes to
	// be made and understood.
	reminderStands = 10 * time.Second
	// reminderLostAfter is how long word of a reminder is waited for before
	// another is decided without it. One still in line then is out of date, so the
	// two are never both said.
	reminderLostAfter = 4 * time.Minute
	// resultLateAfter is when a delivery result has taken too long. The call may
	// still be in line.
	resultLateAfter = 90 * time.Second
	// markerLostAfter is how long word of a marker is waited for. It is reached
	// only after everything ahead of it, so it is given longer than a reminder.
	markerLostAfter = 10 * time.Minute
)

const (
	eventReminderDecided = "oceanic.reminder_decided"
	eventReminderSettled = "oceanic.reminder_settled"
)

// Reminder is the last reminder decided about the assigned level.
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
	// Marker is one decided only to learn when the line reaches it.
	Marker bool `json:"marker,omitempty"`
}

// reminderSettled is what became of a reminder.
type reminderSettled struct {
	ID     string `json:"id"`
	Unsaid bool   `json:"unsaid,omitempty"`
}

// remind asks for the readback of the assigned level, whose window has closed, unless the
// last time it did is still in line.
func remind(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	owed, now := *state.Assigned, input.Since()
	next := Reminder{ID: input.TransmissionID(), For: owed.ID, At: now, Since: now}
	if state.reminderInLine(now) {
		return rec.Silent("oceanic_reminder_waiting_for_the_channel", readbacks.Arm(owed.ID, now))
	}
	last := state.Reminding
	reminded := last != nil && last.For == owed.ID
	if reminded && last.Unsaid {
		next.Since = last.Since
	}
	next.Marker = !owed.Heard && !reminded
	rec.Add(eventReminderDecided, next)
	var elements []contract.Element
	if !next.Marker {
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: owed.ID})
		if !owed.Heard {
			elements = owed.elements(input)
		}
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction,
		verifyReadbackWords(input.Flight.Callsign, owed.words()), elements, readbacks.Arm(owed.ID, now))
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now
	if !next.Marker {
		outcome.Transmission.StaleAt = now.Add(reminderStands)
	}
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
	if state.Assigned.awaited() != last.For {
		outcome, err := rec.Silent("oceanic_reminder_no_longer_owed")
		return outcome, true, err
	}
	clock := readbacks.Arm(last.For, input.Since())
	switch {
	case unsaid && last.Marker:
		// The call may have gone out just ahead of the marker, so its result is
		// given the time the call takes to play.
		clock.Deadline = clock.Deadline.Add(contract.SayingFor(state.Assigned.Text))
	case unsaid:
		// Looked at again at once, from the timer: it says whether the pilot is
		// answering and whether they are still on the channel, and this does not.
		clock.Deadline = input.Since()
	case result.Delivered && !state.Assigned.Heard:
		// It says the level, so the pilot has heard that too.
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: last.For})
	}
	outcome, err := rec.Silent("oceanic_reminder_settled", clock)
	return outcome, true, err
}

// reminderInLine reports a reminder about the assigned level that nothing has been heard
// of yet.
func (s *State) reminderInLine(now time.Time) bool {
	last := s.Reminding
	if last == nil || s.Assigned == nil || last.For != s.Assigned.ID || last.Unsaid {
		return false
	}
	if last.Marker {
		return now.Sub(last.At) < markerLostAfter
	}
	return now.Sub(last.At) < reminderLostAfter
}

// resultLate reports a level whose delivery result should have come by now.
func (l *Level) resultLate(now time.Time) bool { return now.Sub(l.At) >= resultLateAfter }

// saidAgain reports a level the pilot has, or may have from a second time it was
// said, whatever becomes of the first.
func (s *State) saidAgain(id string) bool {
	if s.Assigned == nil || s.Assigned.ID != id {
		return false
	}
	last := s.Reminding
	return s.Assigned.Heard || last != nil && last.For == id && !last.Marker && !last.Unsaid
}

// markerDone forgets the marker of a level that is known to have been heard.
func (s *State) markerDone(id string) {
	if last := s.Reminding; last != nil && last.Marker && last.For == id {
		s.Reminding = nil
	}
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
	if !reminder.Marker && s.Assigned != nil && s.Assigned.ID == reminder.For && s.Assigned.Reminders > 0 {
		s.Assigned.Reminders--
	}
}
