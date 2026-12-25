package center

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Center watching the radar rather than answering a call.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if !input.OnFrequency() {
		if outcome, called := noContact(state, input); called {
			return outcome, nil
		}
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_center_frequency"}, nil
	}
	// This position sent the aircraft to another channel and the pilot is on
	// it. A centre's published block can list that channel too, so the gate
	// above lets the world change through, and Center must not work an aircraft
	// it has transferred (FAA JO 7110.65 2-1-17). A handoff back, on a missed
	// approach, records another station as the one that handed it, and this
	// stops applying.
	if handedHere(state, input) {
		return contract.Outcome{NoActionReason: "center_aircraft_handed_to_this_channel"}, nil
	}
	rec := &recorder{}
	// The ground before anything else, and alone (terrain_alert.go).
	if outcome, said, err := m.terrainAlert(ctx, rec, &state, input); said || err != nil {
		return outcome, err
	}
	if outcome, asked, err := emergencySquawk(rec, state, input); asked || err != nil {
		return outcome, err
	}
	if stillHere(state, input) && m.handoffOverHere(ctx, state, input) {
		rec.Add(eventHandoffWithdrawn, handoffWithdrawn{At: input.Since()})
		state.withdrawHandoff()
	}
	if outcome, repeated, err := m.repeatHandoff(ctx, rec, state, input); repeated || err != nil {
		return outcome, err
	}
	// Everything after this is about an aircraft in the air: its arrival, its
	// descent, who works it next and the traffic around it. A parked aircraft
	// with a filed plan near its destination would otherwise be cleared for the
	// arrival.
	if input.World.Ownship.OnGround {
		return rec.Silent("center_aircraft_on_the_ground")
	}
	// None of the filed arrival is for an aircraft in an emergency landing
	// somewhere else.
	if !diverting(state) {
		// The arrival comes first: the pilot needs the clearance for the
		// procedure before the frequency change. An arrival already cleared to
		// a runway the field has stopped using is amended before anything else
		// is said about it.
		if outcome, amended, err := m.followRunwayChange(ctx, rec, state, input); amended || err != nil {
			return outcome, err
		}
		// No descent while the aircraft is being told it is too low.
		sinking := state.sinceAlerted(input.Since())
		if !sinking && !state.holdsForTraffic(input.Since()) {
			if outcome, cleared, err := m.descendVia(ctx, rec, state, input); cleared || err != nil {
				return outcome, err
			}
		}
		if outcome, cleared, err := m.clearArrival(ctx, rec, state, input); cleared || err != nil {
			return outcome, err
		}
		// Then the descent, before the handoff to the terminal facility: an
		// arrival still at the flight levels is too high for the approach
		// controller to work.
		if !sinking {
			if outcome, issued, err := m.descend(ctx, rec, state, input); issued || err != nil {
				return outcome, err
			}
		}
	}
	// Then the terminal facility the destination publishes, before who owns the
	// sky here, for the reason in arrival.go.
	if outcome, handed, err := m.toApproach(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	if outcome, handed, err := m.handoff(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	// An aircraft on a vector goes back to its route as soon as the turn is
	// clear.
	if !diverting(state) {
		if outcome, resumed, err := m.resumeRoute(ctx, rec, state, input, false); resumed || err != nil {
			return outcome, err
		}
	}
	// Identification gates only what follows: separation, altitude checks and
	// the traffic call, which need this position to point at a return. The
	// arrival clearance and the handoffs above must not wait for it. An
	// aircraft that crosses the boundary without a handoff is out of reach: the
	// station then resolves to the next centre, which cannot address a pilot
	// still tuned to this one.
	if !state.Identified {
		return rec.Silent("center_has_not_identified_this_aircraft")
	}
	m.noteLevelReached(ctx, rec, state, input)
	// Separation before anything advisory: an aircraft about to lose it is
	// told so first (FAA JO 7110.65 2-1-6), and a level traffic was keeping it
	// from is given as soon as it can be. An aircraft off its level is worked
	// from where it is, and asked about it, before anything is built on the
	// level it left.
	if outcome, said, err := m.safetyAlert(ctx, rec, state, input); said || err != nil {
		return outcome, err
	}
	if outcome, asked, err := m.verifyAltitude(ctx, rec, state, input); asked || err != nil {
		return outcome, err
	}
	if !state.sinceAlerted(input.Since()) {
		if outcome, said, err := m.owedLevel(ctx, rec, state, input); said || err != nil {
			return outcome, err
		}
	}
	if state.TrafficCalled >= maxTrafficCalls {
		return rec.Silent("center_traffic_calls_exhausted")
	}
	track, where, found := nearest(state, input)
	if !found {
		return rec.Silent("center_nothing_worth_calling")
	}
	rec.Add(eventTrafficCalled, trafficCalled{
		TrackID: track.ID, Clock: where.clock, DistanceNM: where.distanceNM,
	})
	return rec.speak(input, contract.CategoryAdvisory,
		trafficWords(input.Flight.Callsign, where, track))
}

// handleTimer is Center noticing that a level it assigned has not been read
// back.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerHandoffAnswerDue:
		return m.offerUnanswered(ctx, state, input)
	case timerAnswerDue:
		// Not a deadline about the pilot: this controller owes an answer, and
		// the timer is due immediately. The wait is for the model.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if !remindingIsMine(state, input) {
			// Another position's instruction, or one this position has handed
			// on: not this frequency's to chase.
			return rec.Silent("center_reminder_not_this_positions")
		}
		arrival := state.ArrivalClearance
		if direct := state.DirectClearance; direct != nil && input.Timer.ID == contract.ReadbackTimerID(direct.ID) {
			// A direct's clock works the way the arrival's does.
			arrival = direct
		}
		if arrival != nil && input.Timer.ID == contract.ReadbackTimerID(arrival.ID) {
			// The arrival's own clock, not the level's: the reminder has to
			// name the instruction that is overdue.
			if arrival.ReadBack || !input.OnFrequency() {
				return rec.Silent("center_readback_already_complete")
			}
			// Not played in the cockpit yet: see the level's check below.
			if !arrival.Heard {
				return rec.Silent("center_clearance_not_yet_heard",
					readbacks.Arm(arrival.ID, input.Since()))
			}
			if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
				return rec.Silent("center_pilot_is_already_answering",
					readbacks.Arm(arrival.ID, input.Since()))
			}
			return rec.speak(input, contract.CategoryClearance,
				verifyReadbackWords(input.Flight.Callsign, arrival.Words()))
		}
		if state.Assigned == nil || state.Assigned.ReadBack {
			return rec.Silent("center_readback_already_complete")
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Assigned.ID) {
			// The clock of a level since replaced. Reminding the pilot of the
			// current level on it would repeat that level whenever an older
			// clock runs out.
			return rec.Silent("center_reminder_for_a_replaced_level")
		}
		// The cockpit has not said the words have played yet, and nobody can be
		// late reading back what they have not heard. The delivery result
		// restarts the clock with the full window; re-arming here only keeps a
		// lost result from leaving the instruction unwatched.
		if !state.Assigned.Heard {
			return rec.Silent("center_level_not_yet_heard",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		// A transmission of the pilot's has been captured since this deadline
		// was set and is still being transcribed or judged. It may be the
		// readback, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("center_pilot_is_already_answering",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_center_frequency")
		}
		if state.Assigned.Reminders >= maxReadbackReminders {
			return rec.Silent("center_readback_unacknowledged")
		}
		assignment := *state.Assigned
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: assignment.ID})
		return rec.speak(input, contract.CategoryInstruction,
			verifyReadbackWords(input.Flight.Callsign, assignment.Words()),
			readbacks.Arm(assignment.ID, input.Since()))

	default:
		return rec.Silent("center_timer_not_recognised")
	}
}
