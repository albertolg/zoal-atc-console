package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Checking the callsign a pilot used against the flight the console believes is
// speaking.
//
// The model may extract the claimed callsign but never decides which aircraft
// is speaking: that comes from the simulator. A mismatch stops this controller
// creating or changing authority, and never reassigns the transmission to
// another flight.

// spokenIdentityMatches reports whether the callsign the pilot used is the one
// this flight is known by, and returns the claimed one where it is not.
//
// A missing callsign matches, because pilots often leave it out after the first
// call. The comparison ignores how a callsign is written ("AC21", "AC 21",
// "ac-21") but compares the whole of it, so AC21 and AC212 differ.
func spokenIdentityMatches(telephony contract.Telephony, input contract.Input, judged judgement) (bool, string) {
	claimed := contract.ReduceCallsign(judged.Slot("callsign"))
	if claimed == "" {
		return true, ""
	}
	known := contract.ReduceCallsign(input.Flight.Callsign)
	if known == "" {
		// The simulator reported no callsign, so there is nothing to compare.
		return true, ""
	}
	if claimed == known || contract.ReduceCallsign(contract.CallsignAsWritten(telephony, judged.Slot("callsign"), input.Flight.Callsign)) == known {
		// Spelled out, or said with the operator's telephony.
		return true, ""
	}
	// The model may cut a callsign short and file the rest in another slot. A
	// claim that begins this flight's callsign is accepted where the transcript
	// has the whole of it.
	if truncated(telephony, input, judged.Slot("callsign")) {
		return true, ""
	}
	return false, judged.Slot("callsign")
}

// needsSettledIdentity reports whether acting on this intent would create or
// change authority, so that the console and the pilot must agree about who is
// speaking. It is the same list needsGoodCapture uses: an emergency is answered
// whoever calls, and a radio check or an opening call decides nothing.
func needsSettledIdentity(said intent) bool { return needsGoodCapture(said) }

// truncated reports whether a claimed callsign is the beginning of this
// flight's own, said in full somewhere in the transcript.
func truncated(telephony contract.Telephony, input contract.Input, claimedWords string) bool {
	if input.Transcript == nil || !contract.CallsignCutShort(telephony, claimedWords, input.Flight.Callsign) {
		return false
	}
	return contract.SaysCallsign(telephony, input.Transcript.Text, input.Flight.Callsign)
}
