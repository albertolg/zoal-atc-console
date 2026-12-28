package oceanic

import (
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination records a centre's handoff at the coast without answering
// it. An aircraft becomes this position's by being in this area, not by a
// message saying it is coming. An emergency in the message is kept, so the
// pilot does not have to declare it again.
func (*Module) handleCoordination(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: input.Coordination.Kind})
	var handed handoff
	if len(input.Coordination.Payload) > 0 {
		_ = json.Unmarshal(input.Coordination.Payload, &handed)
	}
	if handed.Emergency != "" && state.Emergency == nil {
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{
			Distress: handed.Emergency == "distress", Problem: handed.Problem,
		}})
	}
	return rec.Silent("oceanic_coordination_recorded")
}

// handleDelivery records what became of something Oceanic said. With no radar,
// nothing else would show that a pilot never heard an assigned level.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if outcome, settled, err := reminderResult(rec, state, input); settled || err != nil {
		return outcome, err
	}
	if !result.Delivered && state.saidAgain(result.TransmissionID) {
		// The pilot has it from the second time, or is about to.
		return rec.Silent("oceanic_level_said_again_since")
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	if state.Assigned == nil || state.Assigned.ID != result.TransmissionID {
		return rec.Silent("oceanic_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("oceanic_level_delivered", restart...)
	}
	rec.Add(eventLevelWithdrawn, levelWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
	return rec.Silent("oceanic_level_not_delivered", readbacks.Cancel(result.TransmissionID))
}

// playedAwaitingReadback restarts the readback window for a transmission that
// still has to be read back. The window opens when the pilot has heard the
// words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	return readbacks.Played(result, at, state.Assigned.awaited())
}
