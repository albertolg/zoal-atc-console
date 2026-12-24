package tower

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// coordinationCallForGround is a call Ground answers, where Ground is worked on
// this position's own channel.
//
// Into Tuxtla, every position on 118.6, N508SB was told "remain this frequency"
// after landing and asked to taxi to gate 5 fifty seconds later. An instruction
// given on a shared channel brings the next call back to the seat that gave it,
// so the request came here, was taken for a goodbye, and was answered by nobody
// (T58, #1460). It is one controller: the pilot has asked, and Ground answers.
const coordinationCallForGround = "tower.call_for_ground"

// groundCall is the transmission Ground answers: the words as Tower heard them,
// on the aircraft's own count of transmissions.
type groundCall struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence,omitempty"`
	TurnID     string  `json:"turnId,omitempty"`
	Ordinal    uint64  `json:"ordinal,omitempty"`
}

// groundHasIt reports an aircraft on the ground that this position has sent to
// Ground on its own channel.
func groundHasIt(state State, input contract.Input) bool {
	return state.HandedTo == string(contract.RoleGround) && handedOnHere(state, input) && input.World.Ownship.OnGround
}

// forGround reports a call with something in it that this position has no act
// for, and Ground may. A readback is of this position's own instruction, unless
// there is a request behind it, and a runway, a frequency change, a radio check
// and an emergency it answers itself.
func (h *hearing) forGround() bool {
	if h.Doubted {
		return true
	}
	switch h.primary().Intent {
	case intentContact, intentCrossingRequest, intentOffProcedure, intentUnknown:
		return true
	case intentReadback, intentRunwayVacated:
		return h.asksMore()
	}
	return false
}

// asksMore is a report or a readback with a request behind it: "clear of three
// two, request taxi to gate five".
func (h *hearing) asksMore() bool {
	for _, other := range h.Others {
		if other.Intent == intentOffProcedure || other.Intent == intentUnknown {
			return true
		}
	}
	return false
}

// callForGround gives Ground the transmission this position just heard. Nothing
// is said here: the answer is Ground's, in Ground's words, and taking the call
// without a word is what sends the next one straight to Ground.
func (r *recorder) callForGround(input contract.Input) {
	r.Tell(contract.CoordinationEffect{
		Kind: coordinationCallForGround, From: contract.RoleTower, To: contract.RoleGround,
	}, groundCall{
		Text: input.Transcript.Text, Confidence: input.Transcript.Confidence,
		TurnID: input.Transcript.TurnID, Ordinal: input.Transcript.Ordinal,
	})
}
