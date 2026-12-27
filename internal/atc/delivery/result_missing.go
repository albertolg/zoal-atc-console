package delivery

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A clearance nothing says was heard or not.
//
// A call with no delivery result may be lost, or may still be in line, and this
// position is not told which. The line answers that: what is put in it after the
// call is reached after the call. So a reminder is put there that is out of date
// from the start, a marker. It is never said, and word that it was dropped is word
// that the call has had its turn. With no result after that the clearance is said
// again. That it was not heard is never assumed: said again it is the same
// clearance, for a pilot who has it already.

const (
	// resultLateAfter is when a delivery result has taken too long.
	resultLateAfter = 90 * time.Second
	// markerLostAfter is how long word of a marker is waited for. It is reached
	// only after everything ahead of it, so it is given longer than a reminder.
	markerLostAfter = 10 * time.Minute
	// reminderLostAfter is the same for a clearance said again. One still in line
	// then is out of date, so two are never both said.
	reminderLostAfter = 4 * time.Minute
)

// resultMissing is the readback clock of a clearance that is not known to have
// played.
func resultMissing(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	clearance, now := *state.Clearance, input.Since()
	watching := readbackTimer(clearance.ID, now)
	call, waiting := state.pending(clearance.ID)
	switch {
	case waiting && now.Sub(call.At) < resultLateAfter:
		return rec.Silent("delivery_clearance_not_yet_heard", watching)
	case clearance.Void || airborne(input):
		return rec.Silent("delivery_clearance_no_longer_holds")
	case !input.OnFrequency():
		// They may never have been cleared, so they are told when they are back.
		return rec.Silent("aircraft_not_addressable_on_delivery_frequency", watching)
	case state.saidAgain(clearance.ID, now):
		return rec.Silent("delivery_reminder_waiting_for_the_channel", watching)
	case clearance.Reminders >= maxReadbackReminders:
		return rec.Silent("delivery_readback_unacknowledged")
	case clearance.ReminderOwedSince.IsZero() && clearance.Reminders == 0 && !state.marked(clearance.ID):
		return mark(rec, input, clearance)
	}
	return remind(rec, input, clearance)
}

// mark puts a marker in line behind a clearance.
func mark(rec *recorder, input contract.Input, clearance Clearance) (contract.Outcome, error) {
	now := input.Since()
	rec.Add(eventTransmissionPending, transmissionPending{
		ID: input.TransmissionID(), Kind: pendingMarker, At: now, For: clearance.ID,
	})
	outcome, err := rec.speak(input, categoryFor(clearance.Rules),
		verifyReadbackWords(input.Flight.Callsign, clearance), readbackTimer(clearance.ID, now))
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now
	return outcome, nil
}

// markerReached is word of a marker. The clearance may have gone out just ahead of
// it, so its result is given the time the clearance takes to play.
func markerReached(rec *recorder, state State, marker Pending, input contract.Input) (contract.Outcome, error) {
	if state.Clearance == nil || state.Clearance.ReadBack || state.Clearance.ID != marker.For {
		return rec.Silent("delivery_reminder_no_longer_owed")
	}
	clock := readbackTimer(marker.For, input.Since())
	clock.Deadline = clock.Deadline.Add(contract.SayingFor(state.Clearance.Text))
	return rec.Silent("delivery_line_has_reached_the_clearance", clock)
}

// marked reports a marker put in line behind this clearance.
func (s *State) marked(id string) bool {
	return slices.ContainsFunc(s.Pending, func(p Pending) bool { return p.Kind == pendingMarker && p.For == id })
}

// saidAgain reports a marker or a reminder of this clearance that nothing has been
// heard of, and that may still be in line.
func (s *State) saidAgain(id string, now time.Time) bool {
	return slices.ContainsFunc(s.Pending, func(p Pending) bool {
		return p.For == id && (p.Kind == pendingMarker && now.Sub(p.At) < markerLostAfter ||
			p.Kind == pendingReminder && now.Sub(p.At) < reminderLostAfter)
	})
}

// mayHaveItAgain reports a clearance said a second time with no word of that yet:
// whatever becomes of the first, the pilot may have it.
func (s *State) mayHaveItAgain(id string) bool {
	return slices.ContainsFunc(s.Pending, func(p Pending) bool { return p.Kind == pendingReminder && p.For == id })
}

// markerDone forgets the marker of a clearance that is known to have been heard.
func (s *State) markerDone(id string) {
	s.Pending = slices.DeleteFunc(slices.Clone(s.Pending), func(p Pending) bool { return p.Kind == pendingMarker && p.For == id })
}
