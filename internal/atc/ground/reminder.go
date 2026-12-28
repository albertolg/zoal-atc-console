package ground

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
	eventReminderDecided = "ground.reminder_decided"
	eventReminderSettled = "ground.reminder_settled"
)

// Reminder is the last reminder decided about the taxi instruction.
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

// askAgain says the taxi again and asks for it back. It takes the place in line of
// a reminder of it that has not been said.
func (*Module) askAgain(rec *recorder, state State, input contract.Input, also ...contract.TimerChange) (contract.Outcome, error) {
	instruction, now := *state.Taxi, input.Since()
	next := Reminder{ID: input.TransmissionID(), For: instruction.ID, At: now, Since: now}
	if last := state.Reminding; last != nil && last.For == instruction.ID {
		next.Since = last.Since
	}
	rec.Add(eventReminderDecided, next)
	rec.Add(eventReadbackOverdue, readbackOverdue{ID: instruction.ID, At: now})
	asking := verifyReadbackWords(input.Flight.Callsign, instruction.Words())
	outcome, err := rec.speak(input, contract.CategoryInstruction, asking,
		append(also, readbackTimer(instruction.ID, now, asking))...)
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
	if state.Taxi == nil || state.Taxi.ReadBack || state.Taxi.ID != last.For {
		outcome, err := rec.Silent("ground_reminder_no_longer_owed")
		return outcome, true, err
	}
	clock := readbackTimer(last.For, input.Since(), nil)
	switch {
	case unsaid && last.Marker:
		// The taxi may have gone out just ahead of the marker, so its result is
		// given the time the taxi takes to play.
		clock = readbackTimer(last.For, input.Since(), state.Taxi.Words())
	case unsaid:
		// Looked at again at once, from the timer: it says whether the pilot is
		// answering and whether they are still on the channel, and this does not.
		clock.Deadline = input.Since()
	case result.Delivered && !state.Taxi.Heard:
		// It says the taxi, so the pilot has heard that too.
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: last.For})
	}
	outcome, err := rec.Silent("ground_reminder_settled", clock)
	return outcome, true, err
}

// reminderInLine reports a reminder about the taxi that nothing has been heard of
// yet.
func (s *State) reminderInLine(now time.Time) bool {
	last := s.Reminding
	return last != nil && !last.Marker && s.Taxi != nil && last.For == s.Taxi.ID && !last.Unsaid && now.Sub(last.At) < reminderLostAfter
}

// reminderOwed reports a reminder about the taxi that was dropped before it was
// said.
func (s *State) reminderOwed() bool {
	return s.Reminding != nil && s.Taxi != nil && s.Reminding.For == s.Taxi.ID && s.Reminding.Unsaid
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
	if !reminder.Marker && s.Taxi != nil && s.Taxi.ID == reminder.For && s.Taxi.Reminders > 0 {
		s.Taxi.Reminders--
	}
}
