package departure

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A reminder waits in line for the channel like everything else, and on a busy
// one the line is minutes long. Two things follow.
//
// A call with no delivery result may be lost, or may still be in line, and this
// position is not told which. The line answers that: what is put in it after the
// call is reached after the call. So the first reminder about a call not known to
// have played is out of date from the start (Transmission.StaleAt). It is never
// said, and word that it was dropped is word that the call has had its turn.
//
// Nothing can be taken out of the line. So a reminder that is to be said stands
// for only a few seconds. One reached later than that is dropped, and this position
// looks again: the pilot who has read back since hears nothing, and the one who
// has not is reminded from the first one's place in line (Transmission.OwedSince).

const (
	// reminderStands is how long a reminder may be said after it was decided:
	// long enough for a channel that is free, and less than a readback takes to
	// be made and understood.
	reminderStands = 10 * time.Second
	// longestInLine is how long word of a transmission is waited for before it is
	// taken to be lost with no other sign of it. No call in the recorded flights
	// waited longer (P63). A line that did would only drop the reminder decided
	// then, which stands no longer than any other.
	longestInLine = 10 * time.Minute
)

const (
	eventReminderDecided = "departure.reminder_decided"
	eventReminderSettled = "departure.reminder_settled"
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
	// Marker is one decided only to learn when the line reaches it.
	Marker bool `json:"marker,omitempty"`
	// Reached is one the line got to and did not say.
	Reached bool `json:"reached,omitempty"`
}

// reminderSettled is what became of a reminder.
type reminderSettled struct {
	ID string `json:"id"`
	// Heard is one that played. It repeats the instruction, so the pilot has
	// heard that too.
	Heard bool `json:"heard,omitempty"`
	// Unsaid is one dropped before it was said.
	Unsaid bool `json:"unsaid,omitempty"`
}

// remind asks for the readback of an instruction whose window has closed, or
// waits for word of the last time it was decided to.
func remind(rec *recorder, state State, said instruction, input contract.Input) (contract.Outcome, error) {
	now := input.Since()
	last, reminded := state.reminderAbout(said.id)
	if reminded && !last.Reached && now.Sub(last.At) < longestInLine {
		return rec.Silent("departure_reminder_waiting_for_the_channel", readbacks.Arm(said.id, now))
	}
	next := Reminder{ID: input.TransmissionID(), For: said.id, At: now, Since: now}
	if reminded && last.Reached {
		next.Since = last.Since
	}
	next.Marker = !said.heard && !reminded
	rec.Add(eventReminderDecided, next)
	if !next.Marker {
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: said.id})
	}
	outcome, err := rec.speak(input, contract.CategoryInstruction,
		verifyReadbackWords(input.Flight.Callsign, said.text.Words()),
		readbacks.Arm(said.id, now))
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
	result := *input.Delivery
	at := slices.IndexFunc(state.Reminding, func(r Reminder) bool { return r.ID == result.TransmissionID && !r.Reached })
	if at < 0 {
		return contract.Outcome{}, false, nil
	}
	reminder := state.Reminding[at]
	unsaid := !result.Delivered && (reminder.Marker || result.Reason == contract.DeliveryStale)
	rec.Add(eventReminderSettled, reminderSettled{ID: reminder.ID, Heard: result.Delivered, Unsaid: unsaid})
	said, _, waiting := awaiting(state, contract.ReadbackTimerID(reminder.For))
	if !waiting {
		outcome, err := rec.Silent("departure_reminder_no_longer_owed")
		return outcome, true, err
	}
	clock := readbacks.Arm(said.id, input.Since())
	switch {
	case unsaid && reminder.Marker:
		// The call may have gone out just ahead of the marker, so its result is
		// given the time the call takes to play.
		clock.Deadline = clock.Deadline.Add(contract.SayingFor(said.text.Text))
	case unsaid:
		// Looked at again at once, from the timer: it says whether the pilot is
		// answering and whether they are still on the channel, and this does not.
		clock.Deadline = input.Since()
	}
	outcome, err := rec.Silent("departure_reminder_settled", clock)
	return outcome, true, err
}

// reminderAbout is the last reminder decided about an instruction.
func (s *State) reminderAbout(id string) (Reminder, bool) {
	at := slices.IndexFunc(s.Reminding, func(r Reminder) bool { return r.For == id })
	if at < 0 {
		return Reminder{}, false
	}
	return s.Reminding[at], true
}

// reminding records a reminder as the last about its instruction, and forgets
// those about instructions no longer awaited.
func (s *State) reminding(reminder Reminder) {
	kept := []Reminder{reminder}
	for _, other := range s.Reminding {
		if _, _, waiting := awaiting(*s, contract.ReadbackTimerID(other.For)); waiting && other.For != reminder.For {
			kept = append(kept, other)
		}
	}
	s.Reminding = kept
}

// reminderSettled records what became of a reminder. One dropped unsaid does not
// count as a reminder given.
func (s *State) reminderSettled(settled reminderSettled) {
	at := slices.IndexFunc(s.Reminding, func(r Reminder) bool { return r.ID == settled.ID && !r.Reached })
	if at < 0 {
		return
	}
	reminder := s.Reminding[at]
	s.Reminding = slices.Clone(s.Reminding)
	if settled.Unsaid {
		s.Reminding[at].Reached = true
	} else {
		s.Reminding = slices.Delete(s.Reminding, at, at+1)
	}
	settle := func(heard *bool, reminders *uint8) {
		if settled.Heard {
			*heard = true
		}
		if settled.Unsaid && !reminder.Marker && *reminders > 0 {
			*reminders--
		}
	}
	if s.Climb != nil && s.Climb.ID == reminder.For {
		settle(&s.Climb.Heard, &s.Climb.Reminders)
	}
	if s.Vector != nil && s.Vector.ID == reminder.For {
		settle(&s.Vector.Heard, &s.Vector.Reminders)
	}
	if s.Speed != nil && s.Speed.ID == reminder.For {
		settle(&s.Speed.Heard, &s.Speed.Reminders)
	}
}

// reminderDone forgets the reminder about an instruction that has been read back,
// or has only now played and so has its whole window to come.
func (s *State) reminderDone(id string, readBack bool) {
	said, _, waiting := awaiting(*s, contract.ReadbackTimerID(id))
	if waiting && said.heard && !readBack {
		return
	}
	s.Reminding = slices.DeleteFunc(slices.Clone(s.Reminding), func(r Reminder) bool { return r.For == id })
}
