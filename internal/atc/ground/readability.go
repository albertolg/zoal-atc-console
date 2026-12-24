package ground

import "github.com/x-z7a/zoal-atc-console/internal/atc/contract"

// minimumCapture is a floor against audio the transcriber could barely read,
// not a promise to detect every wrong digit. It matches the measured boundary
// used by Delivery: the available real-radio samples were just over 0.8, so a
// threshold at 0.55 rejects unusable capture without rejecting the evidence we
// actually have.
const minimumCapture = 0.55

func heardWellEnough(input contract.Input) bool {
	return input.Transcript != nil && input.Transcript.Confidence >= minimumCapture
}

// Routine acts that create, change, or accept surface authority require usable
// capture. Emergency calls deliberately do not: missing a Mayday is a much
// worse error than acknowledging one conservatively.
func needsGoodCapture(said intent) bool {
	return needsSettledIdentity(said)
}

func readability(input contract.Input) bool { return heardWellEnough(input) }
