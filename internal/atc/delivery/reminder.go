package delivery

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// reminderStands is how long a reminder may be said after it was decided: long
// enough for a channel that is free, and less than a readback takes to be made and
// understood.
//
// A reminder waits in line for the channel like everything else, and on a busy one
// the pilot has often read back before it is reached. Nothing can be taken out of
// the line. So one reached later than this is dropped
// (contract.Transmission.StaleAt), and Delivery looks again: a pilot who has read
// back hears nothing, and one who has not is reminded from the first one's place in
// line (contract.Transmission.OwedSince).
const reminderStands = 10 * time.Second

// remind asks for the readback of a clearance whose window has closed.
func remind(rec *recorder, input contract.Input, clearance Clearance) (contract.Outcome, error) {
	now := input.Since()
	rec.Add(eventReadbackOverdue, readbackOverdue{ID: clearance.ID})
	// A reminder the pilot never heard does not count against the limit.
	rec.Add(eventTransmissionPending, transmissionPending{
		ID: input.TransmissionID(), Kind: pendingReminder, At: now, For: clearance.ID,
	})
	var clock []contract.TimerChange
	if !clearance.Heard {
		// Stays watched: no result may come of this one either.
		clock = append(clock, readbackTimer(clearance.ID, now))
	}
	if asked := element(clearance.AskedFor); asked != "" {
		// The pilot owes only one element of the readback, so ask for that
		// rather than the whole clearance.
		return rec.speak(input, contract.CategoryAdvisory,
			readBackWords(input.Flight.Callsign, asked), clock...)
	}
	var elements []contract.Element
	if !clearance.Heard {
		elements = clearance.elements()
	}
	outcome, err := rec.instruct(input, categoryFor(clearance.Rules),
		verifyReadbackWords(input.Flight.Callsign, clearance), elements, clock...)
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now.Add(reminderStands)
	outcome.Transmission.OwedSince = clearance.ReminderOwedSince
	return outcome, nil
}

// reminderUnsaid is a reminder dropped because its turn came too late. It is looked
// at again at once, from the timer: that says whether the pilot is answering and
// whether they are still on the channel, and a delivery result does not.
func reminderUnsaid(rec *recorder, state State, reminder Pending, input contract.Input) (contract.Outcome, error) {
	if state.Clearance == nil || state.Clearance.ReadBack || state.Clearance.ID != reminder.For {
		return rec.Silent("delivery_reminder_no_longer_owed")
	}
	clock := readbackTimer(reminder.For, input.Since())
	clock.Deadline = input.Since()
	return rec.Silent("delivery_reminder_not_said", clock)
}

// reminderSettled keeps the place in line of a reminder that was dropped unsaid,
// and forgets it once one has been said.
func (s *State) reminderSettled(reminder Pending, unsaid bool) {
	if reminder.Kind != pendingReminder && reminder.Kind != pendingMarker || s.Clearance == nil || s.Clearance.ID != reminder.For {
		return
	}
	switch {
	case !unsaid:
		s.Clearance.ReminderOwedSince = time.Time{}
	case s.Clearance.ReminderOwedSince.IsZero():
		s.Clearance.ReminderOwedSince = reminder.At
	}
}
