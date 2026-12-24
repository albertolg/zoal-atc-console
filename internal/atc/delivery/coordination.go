package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller talking to Delivery.
//
// Delivery asks nobody for anything: every element of a clearance it issues is
// its own, so there is no approval it is waiting on and nothing another
// controller can say that moves an aircraft. What arrives is recorded and
// nothing else, which is deliberate rather than unfinished.
func (*Module) handleCoordination(_ State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: input.Coordination.Kind})
	return rec.Silent("delivery_coordination_recorded")
}

// handleDelivery is Delivery learning what became of something it said.
//
// This is where semantic state stops being optimistic, and it used to stop for
// one transmission out of five. A clearance the aircraft never received was
// withdrawn; a handoff it never received still moved the aircraft to Ground, a
// question it never heard still spent the one prompt this controller allows,
// and a correction that never arrived withdrew a clearance the pilot already
// had.
//
// So the result is matched against what was actually said. Every transmission
// that changed something recorded what it meant when it went out, and the undo
// is specific to that: a delivery result carries an ID and nothing else, and
// two transmissions with the same words can mean different things.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)

	pending, waiting := state.pending(result.TransmissionID)
	if !waiting {
		// Nothing was riding on it. A result for a say-again, an advisory, or a
		// transmission this controller has already settled — which is the
		// ordinary case for a result that arrives twice.
		return rec.Silent("delivery_result_recorded")
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		var timers []contract.TimerChange
		switch pending.Kind {
		case pendingClearance, pendingReplacement, pendingReminder, pendingReadbackPrompt:
			// The pilot cannot respond while synthesis and playback are still in
			// progress. A successful delivery result is the first trustworthy
			// timestamp after the whole transmission has finished.
			if state.Clearance != nil && !state.Clearance.ReadBack {
				timers = append(timers, readbackTimer(state.Clearance.ID, input.Since()))
			}
		}
		// Named for what arrived rather than for the fact that something did:
		// an operator reading the journal wants to know which transmission the
		// aircraft got, and every one of these is a different exchange.
		return rec.Silent("delivery_"+string(pending.Kind)+"_delivered", timers...)
	}

	rec.Add(eventTransmissionFailed, transmissionFailed{
		ID: result.TransmissionID, Kind: pending.Kind, Reason: result.Reason,
	})
	switch pending.Kind {
	case pendingClearance:
		// They were never cleared. The clearance goes, and with it the code
		// nobody read to them and the deadline nobody has to meet.
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{
			ID: result.TransmissionID, Reason: result.Reason,
		})
		return rec.Silent("delivery_clearance_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case pendingReplacement:
		// The aircraft still holds what it held before, so nothing is withdrawn
		// and the code stays theirs. What goes is the deadline set for a
		// correction nobody heard; the clearance that is back in force was
		// already read back or is waiting on its own timer.
		return rec.Silent("delivery_replacement_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	default:
		// A handoff, a query or a reminder. The reducer puts each one back; none
		// of them has a deadline of its own to cancel.
		return rec.Silent("delivery_transmission_not_delivered")
	}
}
