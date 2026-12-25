package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// How well the console heard, as opposed to how sure the model is about what it
// read.
//
// The transcriber's confidence is the mean probability of the tokens it chose.
// The model can be certain about words the transcriber was not, so policy
// checks both.
//
// This is a floor against unusable audio, not a filter against mishearing: a
// wrong digit can still score high. Checking a readback against what was issued
// is what catches that.

// minimumCapture is how well the transcriber must have heard a transmission
// before this controller will let it create or change authority. It is set low
// because usable radio transmissions often score only a little above 0.8.
const minimumCapture = 0.55

// heardWellEnough reports whether the capture is good enough to act on. Typed
// text is given full confidence by internal/panel, so this only gates speech.
func heardWellEnough(input contract.Input) bool {
	if input.Transcript == nil {
		return false
	}
	return input.Transcript.Confidence >= minimumCapture
}

// needsGoodCapture reports whether acting on this intent would create or change
// what an aircraft holds, and therefore needs a readable transmission.
//
// Emergencies are left out because missing a real one is far worse than
// acknowledging a false one (see also 7110.65BB 10-1-1 c). Radio checks and
// opening calls are left out because they change no authority.
func needsGoodCapture(said intent) bool {
	switch said {
	case intentClearanceRequest, intentVFRRequest, intentClearanceDetail,
		intentDepartureRequest, intentReadback, intentSquawkReport:
		return true
	default:
		return false
	}
}

// readability is whether the transcriber could read the words. It is not a
// number, because nothing here measures the signal a one-to-five scale
// describes.
func readability(input contract.Input) bool { return heardWellEnough(input) }
