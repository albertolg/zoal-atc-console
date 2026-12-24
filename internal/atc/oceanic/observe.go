package oceanic

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Oceanic watching an aircraft it cannot see.
//
// A procedural controller has nothing to watch, which is exactly why this is so
// short: there are no traffic advisories out here, because separation without
// radar is procedural and this console does not do it. The one thing position
// does decide is when the aircraft has left the area and belongs to somebody
// else.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if state.HandedTo != "" {
		return contract.Outcome{NoActionReason: "oceanic_already_handed_this_aircraft_on"}, nil
	}
	next, known := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	if !known || mine(next, input) || next.FrequencyHz == 0 {
		return contract.Outcome{NoActionReason: "oceanic_aircraft_still_in_this_area"}, nil
	}
	rec := &recorder{}
	if outcome, asked, err := emergencySquawk(rec, state, input); asked || err != nil {
		return outcome, err
	}
	words := contactWords(input.Flight.Callsign, spokenPosition(next), next.FrequencyHz, input.Station.Standard())
	if outcome, handled, proceed, err := m.offerFirst(rec, state, input, next, words); !proceed {
		if !handled {
			return contract.Outcome{NoActionReason: "oceanic_handoff_refused_kept"}, err
		}
		return outcome, err
	}
	return m.transfer(rec, state, input, next, words)
}

// transfer is the handoff itself: the record, the coordination that tells the
// next position the aircraft is theirs, and "contact".
func (m *Module) transfer(rec *recorder, state State, input contract.Input, next contract.StationView, words contract.Words) (contract.Outcome, error) {
	rec.Add(eventHandedOff, handedOff{
		To: next.Role, Station: next.ID, FrequencyHz: next.FrequencyHz,
	})
	handed := handoff{Callsign: input.Flight.Callsign, AltitudeFt: assignedLevel(state)}
	if state.Emergency != nil {
		handed.Emergency, handed.Problem = state.Emergency.Label(), state.Emergency.Problem
	}
	rec.coordinate(coordinationHandoff, next.Role, next.ID, handed)
	if !input.OnFrequency() {
		// They have left the area and are not listening here. The record stands
		// and the next controller has the message; nothing is said into an
		// empty channel.
		return rec.Silent("aircraft_not_addressable_on_oceanic_frequency")
	}
	return rec.instruct(input, contract.CategoryInstruction, words,
		contract.ContactElements(next.ID, next.FrequencyHz, input.Station.FrequencyHz))
}

// assignedLevel is what this controller last put the aircraft at, falling back
// to what the pilot reported.
func assignedLevel(state State) int {
	if state.Assigned != nil {
		return state.Assigned.AltitudeFt
	}
	return state.ReportedAltitudeFt
}

// handleTimer is Oceanic noticing that a level it assigned has not been read
// back. The window is longer than anywhere else in this console because the
// frequency is: a pilot on HF is not always listening to it.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerHandoffAnswerDue:
		return m.offerUnanswered(state, input)
	case timerAnswerDue:
		// The one timer here that is not a deadline about the pilot. It is
		// this controller's own note that it owes somebody an answer, and it
		// comes due immediately: the waiting it exists for is the model's.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.Assigned == nil || state.Assigned.ReadBack {
			return rec.Silent("oceanic_readback_already_complete")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when this position decided was running while the model thought and
		// the reply queued; at CYOW Ground's ran out two seconds before its
		// instruction finished playing, and "verify" followed it at once.
		// Nobody can be late reading back what they have not heard. The
		// delivery result restarts the clock with the full window; this only
		// keeps a lost result from leaving the instruction unwatched.
		if !state.Assigned.Heard {
			return rec.Silent("oceanic_level_not_yet_heard",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("oceanic_pilot_is_already_answering",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_oceanic_frequency")
		}
		if state.Assigned.Reminders >= maxReadbackReminders {
			return rec.Silent("oceanic_readback_unacknowledged")
		}
		level := *state.Assigned
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: level.ID})
		return rec.speak(input, contract.CategoryInstruction,
			verifyReadbackWords(input.Flight.Callsign, level.words()),
			readbacks.Arm(level.ID, input.Since()))

	default:
		return rec.Silent("oceanic_timer_not_recognised")
	}
}
