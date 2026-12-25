package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot giving a clearance back, or refusing part of one.
//
// Cancelling IFR is solely the pilot's prerogative (FAA 7110.65BB 2-1-4 note),
// so there is nothing to approve: the controller acknowledges it and withdraws
// the clearance. 4-2-10 b gives the words: "(call sign) IFR cancellation
// received."

// cancelled handles the pilot giving back the clearance they hold.
func (*Module) cancelled(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		// Nothing to give back. The words were understood, so the answer is not
		// "say again".
		rec.Add(eventCancelled, cancelled{Held: false})
		return rec.speak(input, contract.CategoryAdvisory, nothingToCancelWords(callsign))
	}
	clearance := *state.Clearance
	rec.Add(eventCancelled, cancelled{Held: true, ID: clearance.ID, Rules: string(clearance.Rules)})
	// Withdrawing the clearance also drops what depended on it: the assigned
	// code, the readback timer and the handoff to Ground.
	rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{ID: clearance.ID, Reason: "pilot_cancelled"})
	return rec.speak(input, contract.CategoryAdvisory, cancellationReceivedWords(callsign),
		cancelReadbackTimer(clearance.ID))
}

// refused handles the pilot saying they cannot take what was issued. The
// clearance stands unchanged. The pilot is asked what they can accept, because
// this controller does not invent an alternative.
func (*Module) refused(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		rec.Add(eventRefused, refused{Element: judged.Slot("element"), Held: false})
		return rec.speak(input, contract.CategoryAdvisory, nothingIssuedWords(callsign))
	}
	element := judged.Slot("element")
	rec.Add(eventRefused, refused{Element: element, Held: true, ID: state.Clearance.ID})

	switch element {
	case "altitude":
		return rec.speak(input, contract.CategoryAdvisory, sayAltitudeWords(callsign))
	case "destination":
		return rec.speak(input, contract.CategoryAdvisory, sayDestinationWords(callsign))
	case "departure":
		// A pilot who does not want the SID is expected to say so (4-3-2 c note).
		// The next call names another procedure, or none.
		return rec.speak(input, contract.CategoryAdvisory, sayDepartureWords(callsign))
	default:
		// They did not say which part they cannot take, so ask rather than guess.
		return rec.speak(input, contract.CategoryAdvisory, sayWhatIsUnableWords(callsign))
	}
}
