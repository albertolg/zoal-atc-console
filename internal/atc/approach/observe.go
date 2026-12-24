package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observeStep is one thing Approach may say watching the radar, and whether it
// said it.
type observeStep func(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error)

// observe is Approach watching the radar rather than answering a call.
//
// An arrival that has been cleared for its approach and is close enough belongs
// to the runway, and traffic near any identified aircraft is worth calling.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_approach_frequency"}, nil
	}
	rec := &recorder{}
	// The ground before anything else, and alone (terrain_alert.go).
	if outcome, said, err := m.terrainAlert(ctx, rec, &state, input); said || err != nil {
		return outcome, err
	}
	if !state.Identified {
		return rec.Silent("approach_has_not_identified_this_aircraft")
	}
	if outcome, asked, err := m.emergencySquawk(rec, state, input); asked || err != nil {
		return outcome, err
	}
	transit := passing(state, input.Station.Facility)
	if transit && !input.World.Ownship.OnGround {
		if outcome, handed, err := m.handOnward(ctx, rec, state, input); handed || err != nil {
			return outcome, err
		}
	} else if !transit {
		if outcome, handed, err := m.handoff(ctx, rec, state, input); handed || err != nil {
			return outcome, err
		}
	}
	if input.World.Ownship.OnGround {
		return m.onTheGround(ctx, rec, state, input)
	}
	// Separation before anything advisory (FAA JO 7110.65 2-1-6, 5-5-4).
	if state.HandedTo == "" {
		if outcome, said, err := m.safetyAlert(ctx, rec, state, input); said || err != nil {
			return outcome, err
		}
		if state.Unplayed < maxUnplayed && !state.sinceTerrainAlert(input.Since()) {
			if outcome, said, err := m.resayVisual(rec, state, input); said || err != nil {
				return outcome, err
			}
		}
	}
	if !transit {
		noteLevelHeld(rec, state, input)
		noteWind(rec, state, input)
	}
	if state.sinceTerrainAlert(input.Since()) && state.Emergency == nil {
		// Climbing away from the ground, or checking. A turn or an approach
		// with a descent in it waits until that is over.
		return rec.Silent("approach_ground_first")
	}
	if settling(state, input) {
		if !transit && state.Unplayed < maxUnplayed {
			if outcome, turned, err := m.interceptInTheTurn(ctx, rec, state, input); turned || err != nil {
				return outcome, err
			}
		}
		return rec.Silent("approach_last_instruction_settling")
	}
	if breakingOff(state, input) {
		return rec.Silent("approach_climbing_away_from_traffic")
	}
	if transit {
		// Climbed through this sky toward the level it filed (A76).
		if outcome, climbed, err := m.climbThrough(ctx, rec, state, input); climbed || err != nil {
			return outcome, err
		}
	}
	if !transit && state.Unplayed < maxUnplayed {
		var steps []observeStep
		if state.HandedTo == "" {
			steps = append(steps, m.followRunwayChange, m.owedLevel, m.offVectors)
		}
		steps = append(steps, m.clearVisualWhenClose, m.towardPublished, m.turnOntoFinal, m.turnAgain)
		if state.HandedTo == "" {
			// After the turns, which look at the ground themselves.
			steps = append(steps, m.keepClear)
		}
		// The traffic to follow is offered before the field is given up on
		// (A63).
		steps = append(steps, m.slowDown, m.startVectors, m.pointOutLeader, m.pointOutField, m.giveAltimeter)
		for _, step := range steps {
			if outcome, said, err := step(ctx, rec, state, input); said || err != nil {
				return outcome, err
			}
		}
	}
	if state.TrafficCalled >= maxTrafficCalls {
		return rec.Silent("approach_traffic_calls_exhausted")
	}
	track, where, found := nearest(state, input, m.comingClose(ctx, state, input))
	if !found {
		return rec.Silent("approach_nothing_worth_calling")
	}
	rec.Add(eventTrafficCalled, trafficCalled{
		TrackID: track.ID, Clock: where.Clock, DistanceNM: where.DistanceNM,
	})
	return rec.speak(input, contract.CategoryAdvisory,
		trafficWords(input.Flight.Callsign, where, track))
}

// handleTimer is Approach noticing that a clearance it issued has not been read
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
		if input.World.Ownship.OnGround {
			return rec.Silent("approach_aircraft_on_the_ground")
		}
		if state.Approach == nil || state.Approach.ReadBack {
			return rec.Silent("approach_readback_already_complete")
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Approach.ID) {
			// A deadline set for an instruction since replaced. Into Chicago the
			// timers of a safety alert, a descent and two headings each fired
			// as "verify readback" of the approach clearance that replaced them:
			// four reminders in ten seconds about a clearance twelve seconds old
			// (A24).
			return rec.Silent("approach_reminder_superseded")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when this position decided was running while the model thought and
		// the reply queued; at CYOW Ground's ran out two seconds before its
		// instruction finished playing, and "verify" followed it at once.
		// Nobody can be late reading back what they have not heard. The
		// delivery result restarts the clock with the full window; this only
		// keeps a lost result from leaving the instruction unwatched.
		if !state.Approach.Heard {
			if unheard(*state.Approach, input.Since()) {
				// No word from the cockpit about it at all: it was never
				// played, and nothing will ever say so. Into Minneapolis
				// this re-armed every twenty seconds until the aircraft
				// had landed, and the arrival was never handed to Tower.
				rec.Add(eventApproachWithdrawn, approachWithdrawn{
					ID: state.Approach.ID, Reason: "no_delivery_result",
				})
				return rec.Silent("approach_clearance_never_heard")
			}
			return rec.Silent("approach_clearance_not_yet_heard",
				readbacks.Arm(state.Approach.ID, input.Since()))
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("approach_pilot_is_already_answering",
				readbacks.Arm(state.Approach.ID, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_approach_frequency")
		}
		if state.Approach.Reminders >= maxReadbackReminders {
			return rec.Silent("approach_readback_unacknowledged")
		}
		clearance := *state.Approach
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: clearance.ID})
		return rec.speak(input, contract.CategoryClearance,
			verifyReadbackWords(input.Flight.Callsign, clearance.Words()),
			readbacks.Arm(clearance.ID, input.Since()))

	default:
		return rec.Silent("approach_timer_not_recognised")
	}
}

// One instruction at a time.
//
// Into Chicago this position spoke five times in eighteen seconds: a safety
// alert's "descend and maintain one one thousand", then "descend and maintain
// four thousand", "turn left heading zero seven five" twice and the approach
// clearance. Every one was decided on a world tick two seconds after the last,
// before the one before it had played in the cockpit, let alone been read back
// or flown. The aircraft was still on its old heading, so the extension for
// being too high was given again, the extensions ran out, and it was turned
// onto the ILS at 13,000 feet seventeen miles out (A22). A controller gives an
// instruction, hears it read back and watches the aircraft do it before giving
// the next one; only a safety alert interrupts.

const (
	// settleWindow is how long an instruction not yet read back holds the
	// next one, so one the pilot never answers does not stop the vectors.
	settleWindow = 30 * time.Second
	// turningWindow is how long an aircraft is given to roll out on a heading
	// before this position decides anything from its heading again.
	turningWindow = 90 * time.Second
	// onHeadingDeg is an aircraft that has turned to what it was given.
	onHeadingDeg = 20.0
	// alertHold is how long a safety alert's resolution stands before the
	// encounter may be called over. Into Chicago it ended four seconds after
	// it was said, and the descent it stopped was given straight back (A25).
	alertHold = time.Minute
)

// settling reports an instruction the aircraft has not had the time to act on:
// not read back yet, or a heading it has not turned to.
func settling(state State, input contract.Input) bool {
	assigned := state.Assigned
	if assigned == nil || assigned.At.IsZero() {
		return false
	}
	if waitingToBeSaid(state, input) {
		// Still in line for the channel. Another now would be said behind it.
		return true
	}
	since := input.Since().Sub(assigned.At)
	if !assigned.ReadBack && since < settleWindow {
		return true
	}
	if assigned.Orbit {
		// Turning all the way round: its heading says nothing about whether
		// it has done what it was told until the turn is flown.
		return since < orbitWindow
	}
	return assigned.HeadingDeg > 0 && since < turningWindow &&
		math.Abs(angleBetween(input.World.Ownship.HeadingDeg, assigned.HeadingTrueDeg)) > onHeadingDeg
}
