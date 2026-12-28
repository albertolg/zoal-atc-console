package oceanic

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe decides when the aircraft has left the area and belongs to another
// position. It gives no traffic advisories: separation without radar is
// procedural, and this console does not do it.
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
		// The aircraft has left the area and is not listening here. The handoff
		// is recorded and the next controller has the message, so nothing is
		// said.
		return rec.Silent("aircraft_not_addressable_on_oceanic_frequency")
	}
	return rec.instruct(input, contract.CategoryInstruction, words,
		contract.ContactElements(next.ID, next.FrequencyHz, input.Station.FrequencyHz))
}

// assignedLevel is the level this controller last assigned, or the one the
// pilot last reported when none is assigned.
func assignedLevel(state State) int {
	if state.Assigned != nil {
		return state.Assigned.AltitudeFt
	}
	return state.ReportedAltitudeFt
}

// handleTimer works a deadline this position set: a handoff offer with no
// answer, an answer owed to a pilot who was stood by, or an assigned level not
// yet read back.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerHandoffAnswerDue:
		return m.offerUnanswered(state, input)
	case timerAnswerDue:
		// Not a deadline about the pilot. This controller owes them an answer,
		// and the timer comes due at once.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.Assigned == nil || state.Assigned.ReadBack {
			return rec.Silent("oceanic_readback_already_complete")
		}
		if state.HandedTo != "" {
			// The next controller's aircraft, and this level may be out of date.
			return rec.Silent("oceanic_handed_on")
		}
		// The cockpit has not reported the words played, so the pilot cannot be
		// late reading them back. The delivery result restarts the clock with
		// the full window; arming it here keeps a lost result from leaving the
		// instruction unwatched. Once the result is late, remind finds out
		// whether the call is lost or still in line.
		if !state.Assigned.Heard && !state.Assigned.resultLate(input.Since()) {
			return rec.Silent("oceanic_level_not_yet_heard",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		// A transmission from the pilot has been captured since this deadline
		// was set and is still being transcribed or judged. It may be the
		// readback, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("oceanic_pilot_is_already_answering",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		if !input.OnFrequency() {
			if !state.Assigned.Heard {
				// They may never have been told, so they are when they are back.
				return rec.Silent("aircraft_not_addressable_on_oceanic_frequency",
					readbacks.Arm(state.Assigned.ID, input.Since()))
			}
			return rec.Silent("aircraft_not_addressable_on_oceanic_frequency")
		}
		if state.Assigned.Reminders >= maxReadbackReminders {
			return rec.Silent("oceanic_readback_unacknowledged")
		}
		return remind(rec, state, input)

	default:
		return rec.Silent("oceanic_timer_not_recognised")
	}
}
