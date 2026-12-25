package delivery

import (
	"context"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// squawkGrace is how long a pilot has to set the code after reading the
// clearance back before Delivery asks about it.
const squawkGrace = 2 * time.Minute

// observe checks an aircraft's telemetry against its clearance: whether the
// runway the departure procedure was issued for is still in use, and whether
// the transponder shows the assigned code.
func (m *Module) observe(ctx context.Context, state State, filed contract.FlightPlan, input contract.Input) (contract.Outcome, error) {
	// This gate only stops Delivery addressing an aircraft on another
	// frequency. That aircraft stays in input.World.Tracks.
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_delivery_frequency"}, nil
	}
	if state.Clearance == nil {
		return contract.Outcome{NoActionReason: "delivery_has_no_clearance_in_force"}, nil
	}
	// The field may have changed runways since, and the procedure may not be
	// flown off the new one. The clearance is amended while the pilot is still
	// on this frequency.
	if m.departureOffRunway(ctx, state.Clearance, input) {
		// Plans are not read for ordinary world changes (handle), and composing
		// the clearance again needs one.
		if plan, has := m.filed(ctx, input); has {
			filed = plan
		}
		// The clearance it holds stands in for the request, so the pilot is not
		// asked for anything.
		standing := state.Clearance
		held := judgement{Intent: intentClearanceRequest, Confidence: 1, Slots: contract.Slots{}}
		if standing.DestinationICAO != "" {
			held.Slots["destination_icao"] = standing.DestinationICAO
		}
		if standing.AltitudeFt > 0 {
			held.Slots["altitude_ft"] = fmt.Sprint(standing.AltitudeFt)
		}
		return m.clear(ctx, &recorder{}, state, filed, input, held, standing.Rules)
	}
	clearance := *state.Clearance
	observed := input.World.Ownship.SquawkCode
	if observed <= 0 {
		// No code was reported, which is not the same as squawking 0000.
		return contract.Outcome{NoActionReason: "delivery_no_transponder_code_reported"}, nil
	}
	code := fmt.Sprintf("%04d", observed)

	rec := &recorder{}
	if code == clearance.Squawk {
		if state.SquawkConfirmed {
			return rec.Silent("delivery_squawk_already_confirmed")
		}
		rec.Add(eventSquawkConfirmed, squawkConfirmed{Squawk: code, Source: "telemetry"})
		return rec.Silent("delivery_squawk_confirmed")
	}
	if !clearance.ReadBack {
		// Until the clearance is read back, the old code is the expected one.
		return rec.Silent("delivery_clearance_not_read_back")
	}
	if read := clearance.ReadBackAt; !read.IsZero() && input.Since().Sub(read) < squawkGrace {
		// A pilot sets the code after the clearance and before moving (AIM
		// 4-1-20), so allow time for it.
		return rec.Silent("delivery_squawk_being_set")
	}
	if state.SquawkPrompts >= maxSquawkPrompts {
		// The question is asked at most maxSquawkPrompts times, and later
		// positions can see the code for themselves.
		return rec.Silent("delivery_squawk_unverified")
	}
	rec.Add(eventSquawkQueried, squawkQueried{Expected: clearance.Squawk, Observed: code})
	// A question the pilot never heard does not count against the limit.
	rec.awaiting(input, pendingSquawkQuery, nil)
	return rec.instruct(input, contract.CategoryInstruction,
		verifySquawkWords(input.Flight.Callsign, clearance.Squawk), []contract.Element{contract.Squawk(clearance.Squawk)})
}

// handleTimer acts on one of Delivery's own deadlines.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input, filed contract.FlightPlan) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerReadbackOverdue:
		if state.Clearance == nil || state.Clearance.ReadBack {
			return rec.Silent("delivery_readback_already_complete")
		}
		// The pilot has transmitted since this deadline was set and the words
		// are still being processed. Restart the clock instead of reminding
		// them.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("delivery_pilot_is_already_answering",
				readbackTimer(state.Clearance.ID, input.Since()))
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Clearance.ID) {
			// The deadline belongs to a clearance since corrected or replaced.
			// Setting a new timer does not recall one that has already fired.
			return rec.Silent("delivery_readback_timer_superseded")
		}
		// The clearance has not finished playing in the cockpit, so it cannot
		// be read back yet. The delivery result restarts the clock with the
		// full window; this keeps the clearance watched if that result is lost.
		if !state.Clearance.Heard {
			return rec.Silent("delivery_clearance_not_yet_heard",
				readbackTimer(state.Clearance.ID, input.Since()))
		}
		if !input.OnFrequency() {
			// The aircraft has left the frequency and would not hear a
			// reminder.
			return rec.Silent("aircraft_not_addressable_on_delivery_frequency")
		}
		if state.Clearance.Reminders >= maxReadbackReminders {
			// The clearance stands whether or not it was read back.
			return rec.Silent("delivery_readback_unacknowledged")
		}
		clearance := *state.Clearance
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: clearance.ID})
		// A reminder the pilot never heard does not count against the limit.
		rec.awaiting(input, pendingReminder, nil)
		if asked := element(clearance.AskedFor); asked != "" {
			// The pilot owes only one element of the readback, so ask for that
			// rather than the whole clearance.
			return rec.speak(input, contract.CategoryAdvisory,
				readBackWords(input.Flight.Callsign, asked))
		}
		return rec.speak(input, categoryFor(clearance.Rules),
			verifyReadbackWords(input.Flight.Callsign, clearance))

	case timerClearanceVoid:
		return m.expired(state, input)

	case timerAnswerDue:
		// Not a deadline about the pilot: Delivery owes an answer, and the
		// model works on it in this activation. The timer is due at once.
		return m.answering(ctx, rec, state, stateVersion, input, filed)

	default:
		return rec.Silent("delivery_timer_not_recognised")
	}
}
