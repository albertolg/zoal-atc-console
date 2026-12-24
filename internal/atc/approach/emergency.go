package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Emergency is an aircraft in distress or urgency (FAA JO 7110.65 10-2-1).
type Emergency = contract.Emergency

// An aircraft in an emergency.
//
// Into Chicago "Mayday, Mayday, Air Canada 21, emergency" was told "stand by"
// and then "Approach has no information on that", and so was every call after
// it; the pilot had to take it to the tower (A29). FAA JO 7110.65 10-2-1 starts
// assistance "as soon as enough information has been obtained upon which to
// act", and the minimum is who, the nature of the emergency, and the pilot's
// desires; the aircraft is known, so the rest is asked for. An aircraft in
// distress has priority (2-1-4): a runway it asks for is given whatever the
// flow, with no "unable, traffic", and nothing it says afterwards is stood by.

// emergency answers mayday and pan-pan.
func (m *Module) emergency(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	declared := contract.DeclareEmergency(judged.Intent == intentDistress, judged.Slot("problem"), state.Emergency)
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
	state.Emergency = &declared

	if !landed(input) && (judged.Slot("runway") != "" || judged.Slot("approach") != "") {
		// The desire was in the call: act on it now (10-2-1a). On the ground
		// the runway is where the aircraft is, not where it wants to go.
		outcome, err := m.instrument(ctx, rec, state, input, judged)
		if err == nil {
			outcome.Transmission.Preface(rogerClause(declared))
		}
		return outcome, err
	}
	return rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, emergencyRoger(declared, emergencyAsk(declared))), cancelOutstanding(state)...)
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
// after it: nothing, "_intentions" or "_nature".
func emergencyRoger(emergency Emergency, ask string) contract.Words {
	if emergency.Distress {
		return line("roger_mayday" + ask)
	}
	return line("roger_pan" + ask)
}

// emergencySquawk is the one emergency this position can see before the pilot
// says it: code 7700 (10-2-5e). It is asked about once.
func (m *Module) emergencySquawk(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Emergency != nil || input.World.Ownship.SquawkCode != 7700 {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{Distress: true, Squawk: true}})
	outcome, err := rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, line("squawking_emergency")))
	return outcome, true, err
}
