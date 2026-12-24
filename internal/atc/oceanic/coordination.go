package oceanic

import (
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is a centre handing an aircraft over at the coast.
//
// It is recorded and not answered. An aircraft is this position's because it is
// in this area, and a message saying one is coming does not put it there. The
// one thing taken from it is an emergency: a mayday made to the centre is still
// one over the ocean, and the pilot is not asked to declare it again.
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

// handleDelivery is Oceanic learning what became of something it said.
//
// It matters more here than anywhere else: with no radar, a level the pilot
// never heard is a level nobody would notice them not flying.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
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

// playedAwaitingReadback restarts the readback window where what has just
// played is still waiting to be read back: the window opens when the pilot has
// heard the words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	return readbacks.Played(result, at, state.Assigned.awaited())
}
