package delivery

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An emergency declared on the clearance delivery frequency.
//
// Delivery acknowledges it, stops pursuing any unconfirmed clearance and asks
// for the pilot's intentions. FAA 7110.65BB 10-2-1 a wants the aircraft's
// identification and type, the nature of the emergency and the intentions; the
// pilot has just given the nature, so the intentions are what is asked.
//
// Nothing here alerts a facility or sends equipment (10-1-3), which this
// console does not model.

// emergency is what Delivery does when a pilot says something is wrong.
func (*Module) emergency(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	distress := judged.Intent == intentDistress
	problem := strings.TrimSpace(judged.Slot("problem"))

	rec.Add(eventEmergencyDeclared, emergencyDeclared{
		Distress: distress, Problem: problem,
	})

	// A pilot who has declared is not departing on a clearance they were still
	// copying, and must not be prompted for its readback.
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
