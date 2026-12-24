package delivery

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Somebody in trouble on the clearance delivery frequency.
//
// It is a strange place to declare one and it happens: an aircraft finds smoke
// at the gate, a passenger collapses before push, a crew reads the fuel and
// stops. Whoever they are talking to is who they tell, and until now this
// controller answered all of it with "say again" — because an emergency was not
// one of the things it could hear.
//
// What Delivery can do about it is small and it is not nothing. It can stop
// trying to clear them anywhere, say it heard, and ask the one question the
// book says to ask. 7110.65BB 10-2-1 a is the minimum a controller needs to
// start helping: the aircraft's identification and type, the nature of the
// emergency, and the pilot's intentions. The first is already known from the
// flight, the second the pilot has just said; the third is the question.
//
// Nothing here coordinates, alerts a facility or rolls equipment, and this file
// does not pretend otherwise. Those are 10-1-3's "maximum assistance" and they
// need a facility this console does not model yet. What it must not do is
// answer a mayday with a beacon code.

// emergency is what Delivery does when a pilot says something is wrong.
func (*Module) emergency(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	distress := judged.Intent == intentDistress
	problem := strings.TrimSpace(judged.Slot("problem"))

	rec.Add(eventEmergencyDeclared, emergencyDeclared{
		Distress: distress, Problem: problem,
	})

	// A clearance is withdrawn rather than left standing. A pilot who has
	// declared is not departing on the clearance they were copying, and a
	// console that keeps chasing them for a readback is talking over an
	// emergency it is supposed to be helping with.
	var timers []contract.TimerChange
	if state.Clearance != nil && !state.Clearance.ReadBack {
		clearance := *state.Clearance
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{
			ID: clearance.ID, Reason: "emergency_declared",
		})
		timers = append(timers, cancelReadbackTimer(clearance.ID))
	}

	return rec.speak(input, contract.CategoryEmergencyAssistance,
		emergencyWords(callsign, distress), timers...)
}
