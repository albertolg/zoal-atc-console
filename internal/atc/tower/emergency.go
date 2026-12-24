package tower

import (
	"context"
	"maps"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft in an emergency (#1312).
//
// Tower had no emergency at all: a mayday on short final was judged as
// whatever else the call said, or as nothing, and stood by. FAA JO 7110.65
// 10-2-1 starts assistance as soon as there is enough to act on — who, the
// nature, and the pilot's desires — and an aircraft in distress has priority
// (2-1-4). For a tower the desire that can be acted on at once is the runway:
// an arrival that names one, or already holds a landing clearance, is cleared
// on it now, through the same runway authority as any arrival, so the hold is
// taken before the words are said and a runway somebody else is on is still
// refused. Anything else is asked for.
//
// Nothing already issued is cancelled on the pilot's behalf. An aircraft that
// may be on fire or unable to steer is not given an instruction this position
// invented; only its intentions decide what replaces what it holds.

// Emergency is an aircraft in distress or urgency (FAA JO 7110.65 10-2-1).
type Emergency = contract.Emergency

type emergencyDeclared struct {
	Emergency Emergency `json:"emergency"`
}

// emergency answers mayday and pan-pan.
func (m *Module) emergency(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	declared := contract.DeclareEmergency(judged.Intent == intentDistress, judged.Slot("problem"), state.Emergency)
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
	state.Emergency = &declared

	if landing(state, input, judged) {
		// The desire is the runway, and it is acted on now (10-2-1a). An
		// arrival already cleared that did not repeat its runway lands on the
		// one it was given, rather than being asked which.
		if judged.Slot("runway") == "" {
			slots := contract.Slots{}
			maps.Copy(slots, judged.Slots)
			slots["runway"] = state.Clearance.Runway
			judged.Slots = slots
		}
		outcome, err := m.arrival(ctx, rec, state, input, judged)
		if err == nil {
			// Refused: the aircraft in the way is asked to make room. The
			// coordination joins the outcome already decided.
			m.makeRoom(rec, input, declared)
			outcome.Coordination = rec.Coordination
			outcome.Transmission.Preface(rogerClause(declared))
		}
		return outcome, err
	}

	var timers []contract.TimerChange
	if state.Clearance != nil && !state.Clearance.ReadBack {
		// The reminder to read the clearance back must not talk over the
		// emergency. The clearance itself stands.
		timers = append(timers, readbacks.Cancel(state.Clearance.ID))
	}
	return rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, emergencyRoger(declared, emergencyAsk(declared))), timers...)
}

// landing reports that the emergency is an arrival whose runway is already
// known: it named one, or this position has cleared it to land.
func landing(state State, input contract.Input, judged judgement) bool {
	if input.World.Ownship.OnGround || departing(state) {
		return false
	}
	if judged.Slot("runway") != "" {
		return true
	}
	return state.Clearance != nil && state.Clearance.Kind != ClearanceTakeoff
}

// rogerClause acknowledges the emergency in front of the instruction that
// answers it.
func rogerClause(emergency Emergency) contract.Words {
	if emergency.Distress {
		return line("roger_mayday_clause")
	}
	return line("roger_pan_clause")
}

// emergencyAsk is what is still to be asked of an aircraft that has not said
// where it is going: what is wrong, or, where that is known, what it intends.
func emergencyAsk(emergency Emergency) string {
	if emergency.Problem == "" {
		return "_nature"
	}
	return "_intentions"
}

// emergencyRoger is the emergency acknowledged by its name, and what is asked
// after it: "_intentions" or "_nature".
func emergencyRoger(emergency Emergency, ask string) contract.Words {
	if emergency.Distress {
		return line("roger_mayday" + ask)
	}
	return line("roger_pan" + ask)
}
