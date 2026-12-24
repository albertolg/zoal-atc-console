package oceanic

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft in an emergency.
//
// Into Chicago a mayday to Approach was told "stand by" and then "no
// information", and Oceanic had no act for one either: every role but Delivery
// and Ground stood a pilot in distress by while it reasoned about what they
// meant. FAA JO 7110.65 10-2-1 starts assistance "as soon as enough information
// has been obtained upon which to act", and the minimum is who, the nature of
// the emergency and the pilot's desires; the aircraft is known, so the rest is
// asked for. An aircraft in distress has priority (2-1-4), and nothing it says
// afterwards is stood by. An emergency code is an emergency whether or not
// anything was said (10-2-5e).
//
// Oceanic has no approach to hand an aircraft to and no radar to vector it
// with. Where the pilot says where they are going, it is acknowledged; the
// contingency procedures they fly are theirs.

// Emergency is an aircraft in distress or urgency.
type Emergency = contract.Emergency

type emergencyDeclared struct {
	Emergency Emergency `json:"emergency"`
}

// emergency answers mayday and pan-pan.
func (m *Module) emergency(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	declared := contract.DeclareEmergency(judged.Intent == intentDistress, judged.Slot("problem"), state.Emergency)
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
	state.Emergency = &declared
	if judged.Slot("airport") != "" || judged.Slot("runway") != "" {
		return rec.speak(input, contract.CategoryEmergencyAssistance,
			address(input.Flight.Callsign, emergencyRoger(declared, "")))
	}
	return rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, emergencyRoger(declared, emergencyAsk(declared))))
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

// emergencyIntentions answers anything an aircraft in an emergency says that
// is not an act: what is wanted from them is what they intend.
func emergencyIntentions(rec *recorder, input contract.Input) (contract.Outcome, error) {
	return rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, line("roger_intentions")))
}

// emergencySquawk asks once about code 7700.
func emergencySquawk(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Emergency != nil || input.World.Ownship.SquawkCode != 7700 {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{Distress: true, Squawk: true}})
	outcome, err := rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, line("squawking_emergency")))
	return outcome, true, err
}
