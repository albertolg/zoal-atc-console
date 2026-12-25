package departure

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Departure acting on a position report: alerts first, then the
// handoff, then levels, spacing and vectors, and traffic advisories last.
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
		// Nothing here applies until the aircraft has been radar identified and
		// told so.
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
		// controller's, and this position's assignments may already be out of
		// date.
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
		// After the handoff. An aircraft leaving this airspace by climbing is
		// necessarily above the level this position could assign, and the
		// handoff answers that. What is left is an aircraft still in this
		// airspace and above its assigned level.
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
		// Not dropped: the target is not marked called, so a later position
		// report calls it if it is still there.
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
// It asks rather than instructs, because the reason is unknown: somebody may
// have cleared the aircraft higher on another frequency, the pilot may have
// read back a level nobody issued, or the aircraft may have gone through its
// level. An instruction could amend a clearance this position cannot see.
//
// It asks once per assigned level, and runs after the handoff, because an
// aircraft leaving this airspace upwards is above its assigned level by
// construction.
func (m *Module) verifyAltitude(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	assigned := assignedAltitude(state)
	if assigned <= 0 || state.QueriedAboveFt == assigned {
		return contract.Outcome{}, false, nil
	}
	if climb := state.Climb; climb != nil && climb.AltitudeFt == assigned && !climb.Heard && !climb.ReadBack {
		// The pilot has not yet heard the level, so cannot have gone past it.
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

// handleTimer handles the deadlines this position set. A climb, a vector and a
// speed each arm their own readback timer, so the timer's ID decides which
// instruction is overdue.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerHandoffAnswerDue:
		return m.offerUnanswered(state, input)
	case timerAnswerDue:
		// Not a deadline for the pilot: this position owes an answer, and the
		// timer comes due immediately so the model's delay follows the "stand
		// by".
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.HandedTo != "" {
			// Sent on: the readback is no longer owed on this frequency.
			return rec.Silent("departure_handed_on")
		}
		said, reminders, waiting := awaiting(state, input.Timer.ID)
		if !waiting {
			return rec.Silent("departure_readback_already_complete")
		}
		// The cockpit has not reported the words as played. The deadline was
		// set when this position decided, so it also ran while the reply was
		// queued. The delivery result restarts the clock with the full window;
		// arming it here only keeps a lost result from leaving the instruction
		// unwatched.
		if !said.heard && !resultLost(said, input.Since()) {
			return rec.Silent("departure_instruction_not_yet_heard",
				readbacks.Arm(said.id, input.Since()))
		}
		// A transmission of the pilot's has been captured since this deadline
		// was set and is still being transcribed or judged, so the clock is
		// restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			// Arm the instruction this timer is about, not state.Climb: a
			// vector can be outstanding with no climb at all.
			return rec.Silent("departure_pilot_is_already_answering",
				readbacks.Arm(said.id, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_departure_frequency")
		}
		if reminders >= maxReadbackReminders {
			// Bounded. An unacknowledged climb leaves the aircraft at the
			// altitude it already had, and an unacknowledged vector on its own
			// navigation, both of which are safe.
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
