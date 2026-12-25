package ground

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// emergency acknowledges the condition and asks the first question Ground can
// defend. FAA JO 7110.65BB 10-2-1 calls for identification/type, nature, and
// pilot desires; the flight identifies the aircraft, the pilot supplied the
// nature, and intentions are the remaining fact. Ground does not invent a stop
// or taxi maneuver for an aircraft that may be on fire or unable to steer.
func (*Module) emergency(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	distress := judged.Intent == intentDistress
	rec.Add(eventEmergencyDeclared, emergencyDeclared{
		Distress: distress,
		Problem:  strings.TrimSpace(slot(judged, "problem")),
	})

	// Routine reminders must not talk over the emergency. Existing movement
	// instructions stand, because the pilot may need to keep moving until their
	// intentions are known.
	var timers []contract.TimerChange
	if state.Taxi != nil && !state.Taxi.ReadBack {
		timers = append(timers, cancelReadbackTimer(state.Taxi.ID))
	}
	if state.OfferedToTower != "" && state.AwayAtTower == "" {
		// Withdraw an offer Tower has not answered: an acceptance arriving
		// afterwards would send an aircraft in trouble to another frequency.
		rec.Add(eventHandoffWithdrawn, handoffWithdrawn{
			Runway: state.OfferedToTower, Reason: "emergency_declared",
		})
		timers = append(timers, cancelHandoffTimer(state.OfferedToTower))
	}

	return rec.speak(input, contract.CategoryEmergencyAssistance,
		emergencyWords(input.Flight.Callsign, distress), timers...)
}
