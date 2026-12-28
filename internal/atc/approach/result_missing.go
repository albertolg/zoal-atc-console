package approach

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An approach clearance nothing says was heard or not.
//
// A call with no delivery result may be lost, or may still be in line, and this
// position is not told which. The line answers that: what is put in it after the
// call is reached after the call. So a reminder is put there that is out of date
// from the start, a marker. It is never said, and word that it was dropped is word
// that the clearance has had its turn. With no result after that it is taken back.
//
// A turn onto final needs none. It is not said once it is out of date
// (stale_decisions.go), so it has had its turn long before it is asked about here.

// markerLostAfter is how long word of a marker is waited for. It is reached only
// after everything ahead of it, so it is given longer than a reminder.
const markerLostAfter = 10 * time.Minute

// resultMissing is the readback clock of a clearance not known to have been heard.
func resultMissing(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	clearance, now := *state.Approach, input.Since()
	watching := readbacks.Arm(clearance.ID, now)
	last := state.Reminding
	marked := last != nil && last.Marker && last.For == clearance.ID
	_, perishes := state.unsettled(clearance.ID)
	switch {
	case !unheard(clearance, now):
		return rec.Silent("approach_clearance_not_yet_heard", watching)
	case marked && !last.Unsaid && now.Sub(last.At) < markerLostAfter:
		return rec.Silent("approach_clearance_may_be_in_line", watching)
	case !marked && !perishes && input.OnFrequency():
		return mark(rec, input, clearance, watching)
	case input.PilotIsAnswering(input.Timer.ArmedAtTurn):
		// They may have heard it, and be reading it back.
		return rec.Silent("approach_pilot_is_already_answering", watching)
	}
	// It was never played, and nothing will ever say so. Left standing it would be
	// watched forever and hold up the handoff to Tower.
	rec.Add(eventApproachWithdrawn, approachWithdrawn{ID: clearance.ID, Reason: "no_delivery_result"})
	return rec.Silent("approach_clearance_never_heard")
}

// mark puts a marker in line behind a clearance.
func mark(rec *recorder, input contract.Input, clearance Clearance, watching contract.TimerChange) (contract.Outcome, error) {
	now := input.Since()
	rec.Add(eventReminderDecided, Reminder{ID: input.TransmissionID(), For: clearance.ID, At: now, Since: now, Marker: true})
	outcome, err := rec.speak(input, contract.CategoryClearance,
		verifyReadbackWords(input.Flight.Callsign, clearance.Words()), watching)
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now
	return outcome, nil
}

// markerDone forgets the marker of a clearance that is known to have been heard.
func (s *State) markerDone(id string) {
	if last := s.Reminding; last != nil && last.Marker && last.For == id {
		s.Reminding = nil
	}
}
