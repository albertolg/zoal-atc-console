package center

import (
	"slices"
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
	eventReminderDecided = "center.reminder_decided"
	eventReminderSettled = "center.reminder_settled"
)

// Reminder is the last reminder decided about one instruction.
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

// remind asks for the readback of an instruction whose window has closed, unless
// the last time it did is still in line. next is the clock set with it, if any.
func remind(rec *recorder, state State, input contract.Input, id string, said contract.Words,
	category contract.TransmissionCategory, next ...contract.TimerChange) (contract.Outcome, error) {

	now := input.Since()
	reminder := Reminder{ID: input.TransmissionID(), For: id, At: now, Since: now}
	if at := state.reminderAbout(id); at >= 0 {
		last := state.Reminding[at]
		if !last.Unsaid && now.Sub(last.At) < reminderLostAfter {
			return rec.Silent("center_reminder_waiting_for_the_channel", readbacks.Arm(id, now))
		}
		if last.Unsaid {
			reminder.Since = last.Since
		}
	}
	rec.Add(eventReminderDecided, reminder)
	if !clearedHere(state, id) {
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: id})
	}
	outcome, err := rec.speak(input, category, verifyReadbackWords(input.Flight.Callsign, said), next...)
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now.Add(reminderStands)
	if reminder.Since.Before(now) {
		outcome.Transmission.OwedSince = reminder.Since
	}
	return outcome, nil
}

// reminderResult is word of a reminder. It reports whether the result was one's.
func reminderResult(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	result := *input.Delivery
	at := slices.IndexFunc(state.Reminding, func(r Reminder) bool { return r.ID == result.TransmissionID && !r.Unsaid })
	if at < 0 {
		return contract.Outcome{}, false, nil
	}
	id, marker, heard := state.Reminding[at].For, state.Reminding[at].Marker, state.heard(state.Reminding[at].For)
	unsaid := !result.Delivered && (marker || result.Reason == contract.DeliveryStale)
	rec.Add(eventReminderSettled, reminderSettled{ID: result.TransmissionID, Unsaid: unsaid})
	var clocks []contract.TimerChange
	switch {
	case !state.awaits(id):
		// Read back or replaced while it waited.
	case unsaid && marker:
		// The call may have gone out just ahead of the marker, so its result is
		// given the time the call takes to play.
		reached := readbacks.Arm(id, input.Since())
		reached.Deadline = reached.Deadline.Add(contract.SayingFor(state.textOf(id)))
		clocks = append(clocks, reached)
	case unsaid:
		// Looked at again at once, from the timer: it says whether the pilot is
		// answering and whether they are still on the channel, and this does not.
		again := readbacks.Arm(id, input.Since())
		again.Deadline = input.Since()
		clocks = append(clocks, again)
	case !clearedHere(state, id) || !heard:
		// A level is asked for again. An arrival or a direct is asked for once
		// after it was heard.
		clocks = append(clocks, readbacks.Arm(id, input.Since()))
		if result.Delivered && !heard {
			// It says the instruction, so the pilot has heard that too.
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: id})
		}
	}
	outcome, err := rec.Silent("center_reminder_settled", clocks...)
	return outcome, true, err
}

// awaits reports a transmission this position still wants read back.
func (s *State) awaits(id string) bool {
	return id != "" && (s.Assigned.awaited() == id || s.ArrivalClearance.awaited() == id || s.DirectClearance.awaited() == id)
}

// reminderAbout is where the last reminder about an instruction is, or -1.
func (s *State) reminderAbout(id string) int {
	return slices.IndexFunc(s.Reminding, func(r Reminder) bool { return r.For == id })
}

// reminding records a reminder as the last about its instruction, and forgets
// those about instructions no longer awaited.
func (s *State) reminding(reminder Reminder) {
	kept := []Reminder{reminder}
	for _, other := range s.Reminding {
		if other.For != reminder.For && s.awaits(other.For) {
			kept = append(kept, other)
		}
	}
	s.Reminding = kept
}

// reminderSettled records what became of a reminder. One dropped unsaid does not
// count as a reminder given.
func (s *State) reminderSettled(settled reminderSettled) {
	at := slices.IndexFunc(s.Reminding, func(r Reminder) bool { return r.ID == settled.ID && !r.Unsaid })
	if at < 0 {
		return
	}
	s.Reminding = slices.Clone(s.Reminding)
	if !settled.Unsaid {
		s.Reminding = slices.Delete(s.Reminding, at, at+1)
		return
	}
	s.Reminding[at].Unsaid = true
	id := s.Reminding[at].For
	if !s.Reminding[at].Marker && (!clearedHere(*s, id) || !s.heard(id)) {
		s.countReminder(id, -1)
	}
}
