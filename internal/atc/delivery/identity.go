package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Who the console believes it is talking to, against who the voice says it is.
//
// In the session that started this hardening pass the pilot called themselves
// AC21 on every transmission and the flight fact said N050SB, and nothing
// noticed. Every clearance went out addressed to a name the pilot had never
// used, and the console was satisfied because the runtime's check only asks
// whether a transmission contains the callsign it holds — not whether the
// person speaking agrees.
//
// The model may extract a claimed identity, because working out that "AC21" and
// "Air Canada twenty one" are the same words is exactly what it is for. It may
// never decide which aircraft is speaking. That is a fact about the world, it
// arrives from the simulator, and a controller that let a voice overwrite it
// would clear whoever asked most confidently.
//
// So this compares and refuses, and refuses in one direction only: a mismatch
// stops authority, it does not reassign it.

// spokenIdentityMatches reports whether the callsign the pilot used is the one
// this flight is known by.
//
// Absent is not mismatched. Pilots drop their callsign constantly — on a
// readback, on an answer to a question, on anything after the first
// transmission of a conversation — and refusing all of those would make this
// controller unusable for the sake of a check that had nothing to compare.
//
// The comparison is deliberately loose about how a callsign is written and
// strict about what it contains. "AC21", "AC 21" and "ac-21" are one identity;
// AC21 and AC212 are two, which is why this compares the whole reduced string
// rather than asking whether one contains the other.
func spokenIdentityMatches(telephony contract.Telephony, input contract.Input, judged judgement) (bool, string) {
	claimed := contract.ReduceCallsign(judged.Slot("callsign"))
	if claimed == "" {
		return true, ""
	}
	known := contract.ReduceCallsign(input.Flight.Callsign)
	if known == "" {
		// Nothing to compare against. A flight whose simulator never reported a
		// name is a different problem and belongs to whatever finally makes a
		// callsign mandatory at the door; refusing to work them here would mute
		// a pilot rather than protect one.
		return true, ""
	}
	if claimed == known || contract.ReduceCallsign(contract.CallsignAsWritten(telephony, judged.Slot("callsign"), input.Flight.Callsign)) == known {
		// Spelled out, or said as the operator's telephony: either is the
		// pilot saying their own callsign.
		return true, ""
	}
	// Cut short by the model and the rest filed elsewhere: "We will hold
	// position, delta alpha Lima, 114" came back as callsign "delta alpha Lima"
	// and hold short "114", and Ground asked a pilot who had just said their
	// callsign to verify it. A claim that is the start of this flight's
	// callsign, with the whole callsign in what the pilot said, is the pilot
	// saying it. A claim that is not the start of it is still someone else.
	if truncated(telephony, input, judged.Slot("callsign")) {
		return true, ""
	}
	return false, judged.Slot("callsign")
}

// needsSettledIdentity reports whether acting on this intent would create or
// change authority, and therefore needs the console and the pilot to agree
// about who is speaking.
//
// The same list the capture gate uses, and for the same reason: an emergency is
// answered whoever is calling, and a radio check or an opening call decides
// nothing. Somebody declaring a mayday under a name this console does not
// recognise is still somebody declaring a mayday.
func needsSettledIdentity(said intent) bool { return needsGoodCapture(said) }

// truncated is a claimed callsign that is the beginning of this flight's own,
// said in full somewhere in the transcript.
func truncated(telephony contract.Telephony, input contract.Input, claimedWords string) bool {
	if input.Transcript == nil || !contract.CallsignCutShort(telephony, claimedWords, input.Flight.Callsign) {
		return false
	}
	return contract.SaysCallsign(telephony, input.Transcript.Text, input.Flight.Callsign)
}
