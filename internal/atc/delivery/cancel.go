package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Giving a clearance back, and refusing one.
//
// Both were "say again" until now, and the first of them is the one somebody
// actually noticed: a pilot cancelling IFR was answered as an unintelligible
// transmission, and the console went on believing it had cleared them. The
// readback timer kept chasing them for a clearance they had handed back, the
// transponder check kept measuring them against a code they had abandoned, and
// the handoff to Ground still stood.
//
// Cancelling is not something a controller grants. 7110.65BB 2-1-4's note is
// explicit that it is solely the pilot's prerogative, so there is nothing to
// approve or refuse here — only to hear, to say so, and to stop believing.
// 4-2-10 b gives the words: "(call sign) IFR cancellation received."

// cancelled is the pilot giving back what they hold.
func (*Module) cancelled(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		// Nothing to give back. Said plainly rather than as "say again",
		// because the words arrived perfectly well and a pilot who hears "say
		// again" repeats them.
		rec.Add(eventCancelled, cancelled{Held: false})
		return rec.speak(input, contract.CategoryAdvisory, nothingToCancelWords(callsign))
	}
	clearance := *state.Clearance
	rec.Add(eventCancelled, cancelled{Held: true, ID: clearance.ID, Rules: string(clearance.Rules)})
	// Everything this controller believed because of the clearance goes with
	// it: the aircraft is not cleared anywhere, the code it was given is a code
	// nobody assigned any more, and Ground is not expecting it.
	rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{ID: clearance.ID, Reason: "pilot_cancelled"})
	return rec.speak(input, contract.CategoryAdvisory, cancellationReceivedWords(callsign),
		cancelReadbackTimer(clearance.ID))
}

// refused is the pilot saying they cannot take what was issued.
//
// It is not a readback and it is not a new request. The clearance stays exactly
// as it was — this controller does not withdraw a clearance because somebody
// said they could not take part of it, and it does not invent a different one
// either. What it does is ask what they can accept, because the only altitude
// it will ever issue is one the pilot asked for.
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
		// The SID they were given. 4-3-2 c's note expects exactly this from a
		// pilot who does not want it, and the next thing is theirs to say:
		// another procedure, or none (D66).
		return rec.speak(input, contract.CategoryAdvisory, sayDepartureWords(callsign))
	default:
		// They said they cannot take it without saying which part. Asking which
		// is the whole of the answer: guessing would be this controller
		// deciding what a pilot meant about the one thing they said no to.
		return rec.speak(input, contract.CategoryAdvisory, sayWhatIsUnableWords(callsign))
	}
}
