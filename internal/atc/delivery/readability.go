package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// How well the console heard, as opposed to how sure the model is about what it
// read.
//
// These are two different doubts and only one of them was ever checked. The
// transcriber reports a confidence for every transcript it produces — the mean
// probability of the tokens it chose — and that number reached the judge's
// prompt and no deterministic policy at all. A model can be perfectly certain
// about words the transcriber was not certain of, and until now that produced a
// clearance like any other.
//
// What the number is worth is bounded, and the bound is measured rather than
// assumed. The only two transmissions this console has transcribed from real
// radio scored 0.823 and 0.817, and the second of those is the one that came
// back with "as well" for "as filed", "flight level 2900" for flight level two
// niner zero, and "squat" for squawk. Six thousandths separated a clean
// transmission from a mangled one.
//
// So this is a floor against audio nobody could use, not a filter against
// mishearing. It refuses a transmission the transcriber could barely read; it
// will not catch a confident wrong digit, and nothing here pretends it does —
// that is what checking a readback against what was issued is for.

// minimumCapture is how well the transcriber must have heard a transmission
// before this controller will let it create or change authority.
//
// Set below anything this console has actually received. A gate at 0.8 would
// have refused both real transmissions in its own logs, including the one that
// worked; a gate that refuses every pilot is not a safety measure.
const minimumCapture = 0.55

// heardWellEnough reports whether the capture is good enough to act on.
//
// A typed transmission is certain by construction — those are the pilot's own
// characters, and internal/panel says so when it sets the confidence — so this
// only ever gates speech.
func heardWellEnough(input contract.Input) bool {
	if input.Transcript == nil {
		return false
	}
	return input.Transcript.Confidence >= minimumCapture
}

// needsGoodCapture reports whether acting on this intent would create or change
// what an aircraft holds, and therefore needs a transmission the transcriber
// could actually read.
//
// Somebody in trouble is deliberately not on the list. Refusing to hear a mayday
// because the audio was poor is the worst trade in this file: acknowledging one
// that was not said costs a transmission, and missing one that was costs
// everything. 7110.65BB 10-1-1 c points the same way — if you believe an
// emergency exists, you handle it as one.
//
// Nor are the two that decide nothing. A radio check and an opening call change
// no authority, and a pilot whose audio is poor is exactly who needs an answer
// to a radio check.
func needsGoodCapture(said intent) bool {
	switch said {
	case intentClearanceRequest, intentVFRRequest, intentClearanceDetail,
		intentDepartureRequest, intentReadback, intentSquawkReport:
		return true
	default:
		return false
	}
}

// readability is what this controller can honestly say about how it heard.
//
// Not a number. The scale runs one to five and every one of those is a claim
// about signal and noise that this console has no instrument for; five in
// particular was being invented on every radio check, from nothing more than
// the model having classified the words as a radio check.
//
// What it does have is the transcriber's own confidence, and what that supports
// is a binary: there were words it could read, or there were not. Saying which
// is true is honest and useful. Saying "five" is neither.
func readability(input contract.Input) bool { return heardWellEnough(input) }
