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
	// it. A centre's published block can list that channel too — Montreal's
	// lists Montreal Arrival's 118.9 — so the gate above lets the world change
	// through, and Center went on working AC4552 over Approach: two traffic
	// alerts with resolutions, one "descend and maintain one thousand
	// immediately" to an aircraft Approach had at three thousand on the ILS
	// (C74). The transfer of communications gave the aircraft away (FAA JO
	// 7110.65 2-1-17); from here the position it went to does the talking. A
	// handoff back, on a missed approach, records another station as the one
	// that handed it, and this stops applying.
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
	// descent, who works it next and the traffic around it. An aeroplane on the
	// ground is not flying any of that yet, whatever its filed plan says (C73).
	// At Centre Bush, N172SP sat parked on 120.9 with a plan into Queenstown 50
	// miles away, and every "New Flight" wiped this position's memory of having
	// said it, so each one was answered "cleared via the UBDA6B arrival".
	if input.World.Ownship.OnGround {
		return rec.Silent("center_aircraft_on_the_ground")
	}
	// None of the filed arrival is for an aircraft in an emergency landing
	// somewhere else: it is going straight there, as it is able.
	if !diverting(state) {
		// The arrival first, because it is the thing the pilot needs before the
		// frequency change: a handoff that arrives before the clearance for the
		// procedure leaves them talking to a new controller about a route the last
		// one never gave them.
		// An arrival already cleared, to a runway the field has stopped using,
		// is amended before anything else is said about it (#1237).
		if outcome, amended, err := m.followRunwayChange(ctx, rec, state, input); amended || err != nil {
			return outcome, err
		}
		// No descent while the aircraft is being told it is too low.
		sinking := state.sinceAlerted(input.Since())
		if !sinking {
			if outcome, cleared, err := m.descendVia(ctx, rec, state, input); cleared || err != nil {
				return outcome, err
			}
		}
		if outcome, cleared, err := m.clearArrival(ctx, rec, state, input); cleared || err != nil {
			return outcome, err
		}
		// Then down, before the terminal facility: an arrival handed over at the
		// flight levels is one the approach controller cannot yet do anything with.
		if !sinking {
			if outcome, issued, err := m.descend(ctx, rec, state, input); issued || err != nil {
				return outcome, err
			}
		}
	}
	// Then the terminal facility their destination publishes, which is a
	// different question from who owns the sky here and is asked first for the
	// reason in arrival.go.
	if outcome, handed, err := m.toApproach(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	if outcome, handed, err := m.handoff(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	// An aircraft on somebody's vector goes back to its route as soon as the
	// turn is clear (C54).
	if !diverting(state) {
		if outcome, resumed, err := m.resumeRoute(ctx, rec, state, input, false); resumed || err != nil {
			return outcome, err
		}
	}
	// Identification gates the traffic call and nothing before it.
	//
	// It used to gate the whole of this function, and that cost a live flight
	// everything an enroute controller does. AC21 checked in and was never
	// recorded as radar contact, so 897 world changes were refused with
	// `center_has_not_identified_this_aircraft` while the aeroplane sat inside
	// Toronto Centre's airspace on Toronto Centre's frequency, plainly being
	// worked: this position had already issued it flight level three three zero
	// and taken the readback.
	//
	// What the refusals ate, in the order the pilot should have had them: the
	// arrival procedure, due a hundred miles out; the handoff to the terminal
	// facility; and the handoff to Montreal Centre when the aircraft crossed the
	// boundary. The last one is the trap. Once across, the station resolves to
	// the position that owns the sky, and that position cannot address a pilot
	// still tuned to the one behind them — so 308 more outcomes committed
	// `aircraft_not_addressable_on_center_frequency`, three requests for lower
	// went unanswered, and the pilot found Montreal themselves.
	//
	// So the gate belongs here. Identification is about whether this position
	// can point at a return and tell somebody about it, which is what a traffic
	// call needs. It is not about whether an aeroplane that was coordinated to
	// this position and has reached the edge of its airspace gets handed on:
	// that one must never wait for anything, because the aircraft leaves either
	// way and the only question is whether anybody is talking to it.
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
		// The one timer here that is not a deadline about the pilot. It is
		// this controller's own note that it owes somebody an answer, and it
		// comes due immediately: the waiting it exists for is the model's.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if !remindingIsMine(state, input) {
			// Another position's instruction, or one this position has
			// handed on: not this frequency's to chase (C55).
			return rec.Silent("center_reminder_not_this_positions")
		}
		arrival := state.ArrivalClearance
		if direct := state.DirectClearance; direct != nil && input.Timer.ID == contract.ReadbackTimerID(direct.ID) {
			// A direct's clock works the way the arrival's does.
			arrival = direct
		}
		if arrival != nil && input.Timer.ID == contract.ReadbackTimerID(arrival.ID) {
			// The arrival's own clock. It is not the level's, and reminding a
			// pilot about a level they read back because the arrival is
			// overdue says the wrong instruction at them.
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
			// level standing now, on a clock that is not its own, says it
			// again whenever an older one runs out: into San Diego a second
			// safety alert's level was given while the first's clock still
			// ran (#1266).
			return rec.Silent("center_reminder_for_a_replaced_level")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when this position decided was running while the model thought and
		// the reply queued; at CYOW Ground's ran out two seconds before its
		// instruction finished playing, and "verify" followed it at once.
		// Nobody can be late reading back what they have not heard. The
		// delivery result restarts the clock with the full window; this only
		// keeps a lost result from leaving the instruction unwatched.
		if !state.Assigned.Heard {
			return rec.Silent("center_level_not_yet_heard",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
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
