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

// observe is Delivery watching the aircraft rather than answering a radio call.
//
// Two things are worth watching. The transponder: a clearance is issued to a
// code, and until the aircraft is squawking it, everybody downstream is
// looking at a target that belongs to nobody. And the runway in use, which the
// departure procedure in the clearance is flown off.
func (m *Module) observe(ctx context.Context, state State, filed contract.FlightPlan, input contract.Input) (contract.Outcome, error) {
	// Off-frequency aircraft still remain in input.World.Tracks. This gate only
	// prevents Delivery from addressing the flight; it never filters
	// surveillance.
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_delivery_frequency"}, nil
	}
	if state.Clearance == nil {
		return contract.Outcome{NoActionReason: "delivery_has_no_clearance_in_force"}, nil
	}
	// And the runway it was issued for: a field that has turned round since
	// is departing another, and the procedure the aircraft holds may not be
	// flown off it. Amended while the pilot is still here to hear it.
	if m.departureOffRunway(ctx, state.Clearance, input) {
		// The plan is read here and not on every world change, because this
		// is the rare one that needs it: the clearance is composed again.
		if plan, has := m.filed(ctx, input); has {
			filed = plan
		}
		// What the aircraft already holds is what it asked for, so nothing
		// is asked of a pilot who did not call.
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
		// The simulator reported no code, which is not the same as an aircraft
		// squawking zero and is not evidence of anything.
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
		// They have not accepted the clearance yet, so the code they are
		// squawking is the one they had before it. Asking about it now is
		// asking about a clearance the pilot has not acknowledged.
		return rec.Silent("delivery_clearance_not_read_back")
	}
	if read := clearance.ReadBackAt; !read.IsZero() && input.Since().Sub(read) < squawkGrace {
		// Read back moments ago. A pilot sets the code after the clearance,
		// before they push or taxi (AIM 4-1-20), and out of LaGuardia on 24
		// October "verify squawk" came two seconds after "readback correct",
		// at the gate, with the code still on 2000.
		return rec.Silent("delivery_squawk_being_set")
	}
	if state.SquawkPrompts >= maxSquawkPrompts {
		// Asked once. A controller who keeps asking about a transponder is
		// talking over everybody else on the frequency, and the code the
		// aircraft is squawking is visible to whoever needs it next.
		return rec.Silent("delivery_squawk_unverified")
	}
	rec.Add(eventSquawkQueried, squawkQueried{Expected: clearance.Squawk, Observed: code})
	// This controller allows itself one of these. A question nobody was asked
	// must not be the one it spends.
	rec.awaiting(input, pendingSquawkQuery, nil)
	return rec.instruct(input, contract.CategoryInstruction,
		verifySquawkWords(input.Flight.Callsign, clearance.Squawk), []contract.Element{contract.Squawk(clearance.Squawk)})
}

// handleTimer is Delivery noticing that something it is waiting for has not
// happened.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input, filed contract.FlightPlan) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerReadbackOverdue:
		if state.Clearance == nil || state.Clearance.ReadBack {
			return rec.Silent("delivery_readback_already_complete")
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("delivery_pilot_is_already_answering",
				readbackTimer(state.Clearance.ID, input.Since()))
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Clearance.ID) {
			// A deadline set for a clearance that has since been corrected,
			// amended or replaced. Both timers are real and both are in flight,
			// because setting the new one does not un-fire the old one; acting
			// on the stale one would chase a pilot about a clearance they heard
			// seconds ago, and consume a reminder doing it.
			return rec.Silent("delivery_readback_timer_superseded")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when this position decided was running while the model thought and
		// the reply queued; at CYOW Ground's ran out two seconds before its
		// instruction finished playing, and "verify" followed it at once.
		// Nobody can be late reading back what they have not heard. The
		// delivery result restarts the clock with the full window; this only
		// keeps a lost result from leaving the instruction unwatched.
		if !state.Clearance.Heard {
			return rec.Silent("delivery_clearance_not_yet_heard",
				readbackTimer(state.Clearance.ID, input.Since()))
		}
		if !input.OnFrequency() {
			// The aircraft is not listening here any more. Asking again would
			// be transmitting into an empty channel.
			return rec.Silent("aircraft_not_addressable_on_delivery_frequency")
		}
		if state.Clearance.Reminders >= maxReadbackReminders {
			// Bounded on purpose. The clearance stands whether or not it was
			// read back, and the aircraft is on the ground either way.
			return rec.Silent("delivery_readback_unacknowledged")
		}
		clearance := *state.Clearance
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: clearance.ID})
		// Two of these, and a reminder nobody heard is not one of them.
		rec.awaiting(input, pendingReminder, nil)
		if asked := element(clearance.AskedFor); asked != "" {
			// The pilot has read the clearance back and owes one element of
			// it. Reading them the whole clearance again sends them back to
			// the start of a readback they had nearly finished.
			return rec.speak(input, contract.CategoryAdvisory,
				readBackWords(input.Flight.Callsign, asked))
		}
		return rec.speak(input, categoryFor(clearance.Rules),
			verifyReadbackWords(input.Flight.Callsign, clearance))

	case timerClearanceVoid:
		return m.expired(state, input)

	case timerAnswerDue:
		// The one timer here that is not a deadline about the pilot. It is this
		// controller's own note to itself that it owes somebody an answer, and
		// it comes due immediately: the waiting it exists for is the model's,
		// and it happens on this activation rather than with a pilot listening
		// to silence.
		return m.answering(ctx, rec, state, stateVersion, input, filed)

	default:
		return rec.Silent("delivery_timer_not_recognised")
	}
}
