package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observeStep is one thing Approach may say from watching the radar. The bool
// reports whether it said it.
type observeStep func(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error)

// observe is Approach watching the radar rather than answering a call. It says
// at most one thing, so the order of the steps is their priority.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_approach_frequency"}, nil
	}
	rec := &recorder{}
	// Terrain comes before everything else (terrain_alert.go).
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
		if !transit {
			state = m.noteAlongFinal(ctx, rec, state, input)
		}
		if outcome, said, err := m.safetyAlert(ctx, rec, state, input); said || err != nil {
			return outcome, err
		}
		if state.Unplayed < maxUnplayed && !state.sinceTerrainAlert(input.Since()) {
			if outcome, said, err := m.resayVisual(ctx, rec, state, input); said || err != nil {
				return outcome, err
			}
		}
	}
	if !transit {
		noteLevelHeld(rec, state, input)
		noteWind(rec, state, input)
		state.Leaving = m.noteLeaving(ctx, rec, state, input)
	}
	if state.sinceTerrainAlert(input.Since()) && state.Emergency == nil {
		// Climbing away from the ground, or checking. A turn, or an approach
		// with a descent in it, waits until that is over.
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
		// Climb it through this airspace toward its filed level.
		if outcome, climbed, err := m.climbThrough(ctx, rec, state, input); climbed || err != nil {
			return outcome, err
		}
	}
	if !transit && state.Unplayed < maxUnplayed && !clearanceWaiting(state, input) {
		var steps []observeStep
		if state.HandedTo == "" {
			steps = append(steps, m.followRunwayChange, m.vectorAgain, m.owedLevel, m.offVectors)
		}
		steps = append(steps, m.clearVisualWhenClose, m.towardPublished, m.turnOntoFinal, m.turnBack, m.turnAgain)
		if state.HandedTo == "" {
			// After the turns, which check terrain themselves.
			steps = append(steps, m.keepClear, m.climbToJoin)
		}
		// Offer the traffic to follow before giving up on the field being
		// reported in sight.
		steps = append(steps, m.slowDown, m.startVectors, m.pointOutLeader, m.pointOutField, m.giveAltimeter)
		if m.keptAway(ctx, state, input) {
			// Turned for traffic, and nothing turns it back into it.
			steps = []observeStep{m.owedLevel, m.keepClear}
		}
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

// handleTimer acts on a deadline this position set: an unanswered handoff, an
// answer it owes, or a clearance not read back.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerHandoffAnswerDue:
		return m.offerUnanswered(ctx, state, input)
	case timerAnswerDue:
		// Not a deadline about the pilot: it is this controller's own note
		// that it owes an answer, and it comes due immediately.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if input.World.Ownship.OnGround {
			return rec.Silent("approach_aircraft_on_the_ground")
		}
		if state.Approach == nil || state.Approach.ReadBack {
			return rec.Silent("approach_readback_already_complete")
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Approach.ID) {
			// The deadline was set for an instruction that has since been
			// replaced, so it says nothing about the clearance now
			// outstanding.
			return rec.Silent("approach_reminder_superseded")
		}
		// The cockpit has not reported that the words have played, and a pilot
		// cannot be late reading back what they have not heard. The delivery
		// result restarts the clock with the full window; re-arming here only
		// keeps a lost result from leaving the clearance unwatched.
		if !state.Approach.Heard {
			if unheard(*state.Approach, input.Since()) {
				// No delivery result at all: it was never played, and nothing
				// will ever say so. Withdraw it, or this would re-arm forever
				// and hold up the handoff to Tower.
				rec.Add(eventApproachWithdrawn, approachWithdrawn{
					ID: state.Approach.ID, Reason: "no_delivery_result",
				})
				return rec.Silent("approach_clearance_never_heard")
			}
			return rec.Silent("approach_clearance_not_yet_heard",
				readbacks.Arm(state.Approach.ID, input.Since()))
		}
		// The pilot is already answering: a transmission captured since this
		// deadline was set is still being transcribed or judged. Restart the
		// clock rather than talk over it.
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

// One instruction at a time. World ticks come faster than an instruction can
// be played, read back and flown, so deciding on every tick would repeat or
// contradict instructions the aircraft has not had time to act on. Only a
// safety alert interrupts.

const (
	// settleWindow is how long an instruction not yet read back holds the
	// next one, so one the pilot never answers does not stop the vectors.
	settleWindow = 30 * time.Second
	// turningWindow is how long an aircraft is given to roll out on a heading
	// before this position decides anything from its heading again.
	turningWindow = 90 * time.Second
	// onHeadingDeg is how close to its assigned heading an aircraft must be to
	// count as having turned to it.
	onHeadingDeg = 20.0
	// alertHold is how long a safety alert's resolution stands before the
	// encounter may be called over, so the descent it stopped is not given
	// straight back.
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
		// Still queued for the channel; another instruction would play behind
		// it.
		return true
	}
	since := input.Since().Sub(assigned.At)
	if !assigned.ReadBack && since < settleWindow {
		return true
	}
	if assigned.Orbit {
		// In a full turn its heading says nothing about whether it has done
		// what it was told until the turn is flown.
		return since < orbitWindow
	}
	return assigned.HeadingDeg > 0 && since < turningWindow &&
		math.Abs(angleBetween(input.World.Ownship.HeadingDeg, assigned.HeadingTrueDeg)) > onHeadingDeg
}
