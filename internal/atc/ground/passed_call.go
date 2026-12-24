package ground

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A call another seat heard on this position's own channel and gives to Ground
// to answer. Where a field publishes one channel for several positions they are
// one controller, and the pilot has already asked.
//
// Delivery was the first. At TBPB, Adams Ground on 121.9, AA1123 asked to taxi
// three times and was answered by the Delivery half each time, "unable, request
// taxi on this frequency". Tower and Approach have the same call to pass after a
// landing: into Tuxtla "request taxi to gate 5" reached the seat that had landed
// the aircraft, and was answered by nobody (G91, #1460).
var callsForGround = map[string]contract.Role{
	"delivery.call_for_ground": contract.RoleDelivery,
	"tower.call_for_ground":    contract.RoleTower,
	"approach.call_for_ground": contract.RoleApproach,
}

// groundCall is the transmission as the other seat heard it.
type groundCall struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence,omitempty"`
	TurnID     string  `json:"turnId,omitempty"`
	Ordinal    uint64  `json:"ordinal,omitempty"`
}

const eventCallPassed = "ground.call_passed"

// callPassed is which of the pilot's transmissions another seat gave to Ground.
type callPassed struct {
	Turn uint64 `json:"turn"`
}

// callForGround is a call carried here, as the pilot's own transmission.
func callForGround(input contract.Input) (contract.Input, bool) {
	event := input.Coordination
	if event == nil || event.From == "" || callsForGround[event.Kind] != event.From {
		return contract.Input{}, false
	}
	var call groundCall
	if json.Unmarshal(event.Payload, &call) != nil || strings.TrimSpace(call.Text) == "" {
		return contract.Input{}, false
	}
	pilot := input
	pilot.Kind = contract.InputPilotTranscript
	pilot.Coordination = nil
	pilot.Transcript = &contract.Transcript{
		Text: call.Text, Confidence: call.Confidence, TurnID: call.TurnID, Ordinal: call.Ordinal,
	}
	return pilot, true
}

// passedCall judges and answers the call as Ground would have on its own,
// because on this channel it was said to Ground as much as to the seat that
// heard it.
//
// Which turn it was is kept. The runtime counts the turns that reach a role as
// turns, and this one reached it as coordination, so the reminder for the taxi
// it is answered with would take the pilot to be still talking, every time it
// came due.
func (m *Module) passedCall(ctx context.Context, state State, stateVersion uint64, call contract.Input) (contract.Outcome, error) {
	turn := call.Transcript.Ordinal
	state.PassedTurn = turn
	outcome, err := m.handlePilot(ctx, state, stateVersion, call)
	if err != nil || turn == 0 {
		return outcome, err
	}
	event, err := contract.Event(eventCallPassed, callPassed{Turn: turn})
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append(outcome.Events, event)
	return outcome, nil
}

// pastTheReadback sets aside a readback of what the other seat said, for the
// request that came with it: "remaining this frequency, request taxi to gate
// five". Ground has nothing outstanding for it to be a readback of.
func (h *hearing) pastTheReadback(state State, input contract.Input) {
	owed := state.Taxi != nil && !state.Taxi.ReadBack
	if h.Act.Intent != intentReadback || len(h.Others) == 0 || owed || state.heldForTraffic() || !passedHere(state, input) {
		return
	}
	h.Act, h.Others = h.Others[0], h.Others[1:]
	if h.Act.Slots == nil {
		h.Act.Slots = contract.Slots{}
	}
	actRules.DealWithFirst(&h.Heard)
}

// passedHere reports that this transmission is one another seat gave to Ground.
func passedHere(state State, input contract.Input) bool {
	return input.Transcript != nil && input.Transcript.Ordinal != 0 && input.Transcript.Ordinal == state.PassedTurn
}
