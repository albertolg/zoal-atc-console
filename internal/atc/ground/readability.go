package ground

import "github.com/x-z7a/zoal-atc-console/internal/atc/contract"

// minimumCapture is a floor against audio the transcriber could barely read,
// not a promise to detect every wrong digit. It matches Delivery's: usable
// real-radio samples score just over 0.8, so 0.55 rejects unusable capture
// without rejecting those.
const minimumCapture = 0.55

func heardWellEnough(input contract.Input) bool {
	return input.Transcript != nil && input.Transcript.Confidence >= minimumCapture
}

// Routine acts that create, change or accept surface authority require usable
// capture. Emergency calls do not, because missing a Mayday is much worse than
// acknowledging one by mistake.
func needsGoodCapture(said intent) bool {
	return needsSettledIdentity(said)
}

func readability(input contract.Input) bool { return heardWellEnough(input) }
