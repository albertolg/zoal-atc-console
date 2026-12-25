package tower

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// coordinationCallForGround gives Ground a call to answer, where Ground is
// worked on this position's own channel. An instruction given on a shared
// channel brings the pilot's next call back to the seat that gave it, so a
// request meant for Ground can arrive here and has to be passed on.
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

// forGround reports a call that this position has no act for and Ground may
// have. A readback is of this position's own instruction, unless there is a
// request behind it. A runway, a frequency change, a radio check and an
// emergency are answered here.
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
// is said here: Ground answers, and its answer brings the pilot's next call
// straight to Ground.
func (r *recorder) callForGround(input contract.Input) {
	r.Tell(contract.CoordinationEffect{
		Kind: coordinationCallForGround, From: contract.RoleTower, To: contract.RoleGround,
	}, groundCall{
		Text: input.Transcript.Text, Confidence: input.Transcript.Confidence,
		TurnID: input.Transcript.TurnID, Ordinal: input.Transcript.Ordinal,
	})
}
