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

	// Routine reminder traffic must not talk over the emergency. Existing
	// movement instructions are not silently cancelled: the pilot may need to
	// keep moving, and only their intentions and observed conditions can decide
	// what replaces them.
	var timers []contract.TimerChange
	if state.Taxi != nil && !state.Taxi.ReadBack {
		timers = append(timers, cancelReadbackTimer(state.Taxi.ID))
	}
	if state.OfferedToTower != "" && state.AwayAtTower == "" {
		// An offer Tower has not answered, taken back. The aeroplane is not
		// going across a runway now, and an acceptance arriving afterwards
		// would otherwise send somebody in trouble to another frequency.
		rec.Add(eventHandoffWithdrawn, handoffWithdrawn{
			Runway: state.OfferedToTower, Reason: "emergency_declared",
		})
		timers = append(timers, cancelHandoffTimer(state.OfferedToTower))
	}

	return rec.speak(input, contract.CategoryEmergencyAssistance,
		emergencyWords(input.Flight.Callsign, distress), timers...)
}
