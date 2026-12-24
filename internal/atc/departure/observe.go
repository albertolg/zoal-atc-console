package departure

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Departure watching the radar rather than answering a call.
//
// Two things happen out here. An aircraft climbing out of the terminal area
// belongs to whoever owns the sky it has reached, and traffic near it is worth
// calling before the pilot finds it themselves.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if !input.OnFrequency() {
		if m.terrain != nil && state.HandedTo != "" && !state.LeftFrequency {
			rec := &recorder{}
			rec.Add(eventLeftFrequency, struct{}{})
			return rec.Silent("aircraft_not_addressable_on_departure_frequency")
		}
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_departure_frequency"}, nil
	}
	if !state.Identified {
		// Nothing out here is radar control until the aircraft has been
		// identified and told so.
		return contract.Outcome{NoActionReason: "departure_has_not_identified_this_aircraft"}, nil
	}
	rec := &recorder{}
	// The ground before anything else, the traffic included (FAA JO 7110.65
	// 2-1-2).
	if outcome, said, err := m.terrainAlert(ctx, rec, &state, input); said || err != nil {
		return outcome, err
	}
	if outcome, asked, err := emergencySquawk(rec, state, input); asked || err != nil {
		return outcome, err
	}
	if outcome, handed, err := firstOf(ctx, rec, state, input, m.toLandingField, m.handoff); handed || err != nil {
		return outcome, err
	}
	if state.HandedTo != "" {
		// Handed on and not yet off the frequency. The aircraft is the next
		// controller's: out of Toronto, Departure asked it to "verify assigned
		// altitude one two thousand" after sending it to the centre, whose
		// climb it was already taking.
		return rec.Silent("departure_aircraft_handed_on")
	}
	// Separation before anything advisory: an aircraft about to lose it is told
	// so first (FAA JO 7110.65 2-1-6), and a level traffic was keeping it from
	// is given as soon as it can be.
	if outcome, said, err := m.safetyAlert(ctx, rec, state, input); said || err != nil {
		return outcome, err
	}
	if diverting(state) {
		// Going to land as it is able: it is not climbed, spaced, asked about
		// its level or put back on its departure.
		return rec.Silent("departure_aircraft_in_an_emergency_landing")
	}
	if outcome, done, err := firstOf(ctx, rec, state, input,
		m.owedLevel,
		// Overtaking in trail is fixed while there is room, before it is an alert.
		m.spacing,
		m.climbOn,
		// After the handoff, and the ordering is the whole of what makes this
		// answerable. The level this position can assign is bounded by the top of
		// its own airspace, so an aircraft that leaves that airspace by climbing is
		// necessarily above what it was assigned — every vertical departure would ask
		// the question, and the answer to all of them is the handoff that has just
		// happened. What is left is an aircraft still in this airspace and above the
		// level this position gave it, which is a disagreement about this position's
		// own clearance and nobody else's to notice.
		m.verifyAltitude,
		// A turn the ground kept back, given once the aircraft is high enough.
		m.heldVector,
		m.endVector,
	); done || err != nil {
		return outcome, err
	}
	if state.TrafficCalled >= maxTrafficCalls {
		return rec.Silent("departure_traffic_calls_exhausted")
	}
	if recentlySpoke(state, input.Since()) {
		// Not dropped: the target is not marked called, so the next position
		// report after the frequency has had its turn calls it if it is still
		// there.
		return rec.Silent("departure_traffic_waits_its_turn")
	}
	track, where, found := m.trafficWorthCalling(ctx, state, input)
	if !found {
		return rec.Silent("departure_nothing_worth_calling")
	}
	rec.Add(eventTrafficCalled, trafficCalled{
		TrackID: track.ID, Clock: where.Clock, DistanceNM: where.DistanceNM,
		At: input.Since(),
	})
	return rec.speak(input, contract.CategoryAdvisory,
		trafficWords(input.Flight.Callsign, where, track))
}

// step is one thing Departure looks at on a position report. It reports whether
// it decided the report, and then nothing after it is looked at.
type step func(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error)

// firstOf takes the steps in the order they are written and stops at the first
// that decides the report, or fails.
func firstOf(ctx context.Context, rec *recorder, state State, input contract.Input, steps ...step) (contract.Outcome, bool, error) {
	for _, look := range steps {
		if outcome, done, err := look(ctx, rec, state, input); done || err != nil {
			return outcome, done, err
		}
	}
	return contract.Outcome{}, false, nil
}

// recentlySpoke reports whether this position said something to the aircraft
// within trafficSpacing of now: the last advisory, or the climb or vector it
// was last given, or an alert for the ground.
func recentlySpoke(state State, now time.Time) bool {
	last := state.TrafficCalledAt
	if state.Climb != nil && state.Climb.Issued.After(last) {
		last = state.Climb.Issued
	}
	if state.Vector != nil && state.Vector.Issued.After(last) {
		last = state.Vector.Issued
	}
	if state.Speed != nil && state.Speed.Issued.After(last) {
		last = state.Speed.Issued
	}
	if state.TerrainAlert != nil && state.TerrainAlert.At.After(last) {
		last = state.TerrainAlert.At
	}
	return !last.IsZero() && now.Sub(last) < trafficSpacing
}

// verifyAltitude asks about an aircraft that is above the level this position
// assigned it.
//
// A live flight is why it exists. AC21 was cleared to twelve thousand, and was
// observed at 16,160 with FL330 on its strip and nothing said about any of it —
// not by the position that assigned the twelve thousand, and not by anybody
// else. The console could see both numbers the whole time.
//
// What it does is ask. This position does not know why the aircraft is where it
// is: somebody may have cleared it higher on a frequency this console never
// heard, the pilot may have read back a level nobody issued, or the aeroplane
// may simply have gone through its level. Those have different answers and
// this controller cannot tell them apart, so it says what it holds and what it
// sees and lets the pilot resolve it. An instruction issued on a guess would be
// an amendment to a clearance this position cannot see.
//
// Once per assigned level. A controller who asks twice about the same number is
// talking over a frequency somebody else is waiting for, and the aircraft is
// not made safer by the second one.
//
// It runs after the handoff. An aircraft leaving this airspace upwards is above
// its assigned level by construction — the assignment is bounded by the ceiling
// it just climbed through — and the handoff is the answer to that, not a
// question about it.
func (m *Module) verifyAltitude(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	assigned := assignedAltitude(state)
	if assigned <= 0 || state.QueriedAboveFt == assigned {
		return contract.Outcome{}, false, nil
	}
	if climb := state.Climb; climb != nil && climb.AltitudeFt == assigned && !climb.Heard && !climb.ReadBack {
		// Not yet heard: an aircraft cannot have gone past a level it has not
		// been told about. Center asked ACA252 to verify a level five seconds
		// before the instruction played in the cockpit (Center C89).
		return contract.Outcome{}, false, nil
	}
	observed := input.World.Ownship.AltitudeFtMSL
	if observed <= 0 || observed-float64(assigned) <= aboveAssignedFt {
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	rec.Add(eventAltitudeQueried, altitudeQueried{
		AssignedFt: assigned, ObservedFt: int(observed),
	})
	outcome, err := rec.speak(input, contract.CategoryInstruction,
		verifyAssignedAltitudeWords(input.Flight.Callsign, assigned, int(observed),
			issue == "" && field.FlightLevel(observed)))
	return outcome, true, err
}

// handleTimer is Departure noticing that something it issued has not been read
// back.
//
// Which something is decided by the timer's own ID. A climb and a vector each
// set one, and this used to answer every fired timer out of state.Climb — so a
// vector's timer coming due found no climb, said the readback was already
// complete, and the heading went unverified with nothing to show for it.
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
		if state.HandedTo != "" {
			// Sent on: the readback belongs to nobody on this frequency now.
			return rec.Silent("departure_handed_on")
		}
		said, reminders, waiting := awaiting(state, input.Timer.ID)
		if !waiting {
			return rec.Silent("departure_readback_already_complete")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when this position decided was running while the model thought and
		// the reply queued; at CYOW Ground's ran out two seconds before its
		// instruction finished playing, and "verify" followed it at once.
		// Nobody can be late reading back what they have not heard. The
		// delivery result restarts the clock with the full window; this only
		// keeps a lost result from leaving the instruction unwatched.
		if !said.heard && !resultLost(said, input.Since()) {
			return rec.Silent("departure_instruction_not_yet_heard",
				readbacks.Arm(said.id, input.Since()))
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			// The instruction this timer is about, which is not always the
			// climb: a vector-SID check-in whose climb traffic held is a
			// vector alone, and restarting the clock out of state.Climb
			// dereferenced a climb that did not exist and took the
			// controller down at CYYZ (P26).
			return rec.Silent("departure_pilot_is_already_answering",
				readbacks.Arm(said.id, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_departure_frequency")
		}
		if reminders >= maxReadbackReminders {
			// Bounded. An unacknowledged climb leaves the aircraft at the
			// altitude it already had, and an unacknowledged vector leaves it
			// on its own navigation, which are where both are safe.
			return rec.Silent("departure_readback_unacknowledged")
		}
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: said.id})
		return rec.speak(input, contract.CategoryInstruction,
			verifyReadbackWords(input.Flight.Callsign, said.text.Words()),
			readbacks.Arm(said.id, input.Since()))

	default:
		return rec.Silent("departure_timer_not_recognised")
	}
}
