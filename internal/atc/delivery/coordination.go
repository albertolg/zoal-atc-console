package delivery

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination records another controller's message to Delivery and does
// nothing else. Every element of a clearance is Delivery's own, so it never
// waits on an approval.
func (*Module) handleCoordination(_ State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: input.Coordination.Kind})
	return rec.Silent("delivery_coordination_recorded")
}

// handleDelivery is Delivery learning whether something it said reached the
// aircraft.
//
// Every transmission that changed state recorded what it was for when it went
// out. A delivery result carries only an ID, so it is matched against those
// records, and a failure undoes exactly what that transmission changed.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)

	pending, waiting := state.pending(result.TransmissionID)
	if !waiting {
		// Nothing depended on it: an advisory, a say-again, or a transmission
		// already settled, as when a result arrives twice.
		return rec.Silent("delivery_result_recorded")
	}
	if !result.Delivered && state.mayHaveItAgain(result.TransmissionID) {
		return rec.Silent("delivery_clearance_said_again_since")
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		if standing := state.Clearance; pending.Kind == pendingReminder && standing != nil && !standing.Heard && standing.ID == pending.For {
			// It says the clearance, so the pilot has heard that too.
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: standing.ID})
		}
		var timers []contract.TimerChange
		switch pending.Kind {
		case pendingClearance, pendingReplacement, pendingReminder, pendingReadbackPrompt:
			// The readback timer starts here rather than at issue, because the
			// pilot cannot respond until playback has finished.
			if state.Clearance != nil && !state.Clearance.ReadBack {
				timers = append(timers, readbackTimer(state.Clearance.ID, input.Since()))
			}
		}
		// Named by kind so the journal shows which transmission the aircraft got.
		return rec.Silent("delivery_"+string(pending.Kind)+"_delivered", timers...)
	}

	rec.Add(eventTransmissionFailed, transmissionFailed{
		ID: result.TransmissionID, Kind: pending.Kind, Reason: result.Reason,
	})
	switch pending.Kind {
	case pendingClearance:
		// They were never cleared, so the clearance, its code and its readback
		// deadline all go.
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{
			ID: result.TransmissionID, Reason: result.Reason,
		})
		return rec.Silent("delivery_clearance_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case pendingReplacement:
		// The aircraft still holds its earlier clearance and code. Only the
		// replacement's readback deadline is cancelled.
		return rec.Silent("delivery_replacement_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case pendingMarker:
		return markerReached(rec, state, pending, input)

	case pendingReminder:
		if result.Reason == contract.DeliveryStale {
			return reminderUnsaid(rec, state, pending, input)
		}
		return rec.Silent("delivery_transmission_not_delivered")

	default:
		// A handoff or a query. The reducer restores each one, and
		// none has a deadline to cancel.
		return rec.Silent("delivery_transmission_not_delivered")
	}
}
