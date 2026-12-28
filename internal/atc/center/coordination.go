package center

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller handing an aircraft over.
//
// Center takes aircraft from terminal positions below it and from the centres
// beside it. What arrives is recorded and nothing is transmitted: this position
// still identifies the aircraft from its own airspace, because the message does
// not prove where the aircraft is.
//
// A heading in the handoff is taken as a vector still in force, whatever
// airspace the aircraft is in, and this position owns getting it back to its
// route.
func (*Module) handleCoordination(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: input.Coordination.Kind})
	var handed handoff
	if json.Unmarshal(input.Coordination.Payload, &handed) != nil {
		return rec.Silent("center_coordination_recorded")
	}
	if state.HandedTo != "" && strings.HasSuffix(input.Coordination.Kind, ".handoff") &&
		input.Since().After(state.HandedAt) {
		// Handed back after this position handed it on: the aircraft is this
		// position's again, and the handoff it made is over. Otherwise its next
		// check-in would be answered by repeating the old handoff.
		rec.Add(eventHandoffWithdrawn, handoffWithdrawn{At: input.Since()})
	}
	if handed.SameChannel && !state.Identified {
		// From this centre's own departure seat: the same controller, who
		// identified the aircraft off the runway.
		rec.Add(eventRadarContact, radarContact{AltitudeFt: handed.AltitudeFt, Station: input.Station.ID,
			FromFt: int(readout(input.World.Ownship, handed.AltitudeFt))})
	}
	if handed.HeadingDeg > 0 {
		rec.Add(eventVectorTaken, OnVector{HeadingDeg: handed.HeadingDeg, Toward: handed.Toward, From: "handoff"})
	}
	if input.Coordination.From == contract.RoleCenter && input.Coordination.Kind == coordinationHandoff &&
		handed.FromStation != input.Station.ID {
		// Another centre's handoff. This position starts from what it was told:
		// the level, the arrival and whether it is descending via it, the
		// direct, who sent it, and an emergency. Nothing given here is given
		// again.
		rec.Add(eventHandoffReceived, handoffReceived{
			From: handed.FromStation, AltitudeFt: handed.AltitudeFt, Lowered: handed.Lowered,
			Arrival: handed.Arrival, DescendVia: handed.DescendVia,
			ArrivalTransition: handed.ArrivalTransition, ArrivalVia: handed.ArrivalVia,
			DescendViaFt: handed.DescendViaFt, DescendViaLanding: handed.DescendViaLanding,
			Direct: handed.Direct, At: input.Since(),
		})
	}
	if input.Coordination.Kind == departureHandoff && handed.AltitudeFt > 0 {
		// Not an assignment: Departure sends what the pilot told it where it
		// gave no climb itself, and the strip still says what is owed.
		rec.Add(eventLevelHanded, levelHanded{
			AltitudeFt: handed.AltitudeFt, FromFt: int(readout(input.World.Ownship, handed.AltitudeFt))})
	}
	if handed.Emergency != "" && state.Emergency == nil {
		// From whichever position: a mayday made to Departure still stands
		// after the aircraft has left the terminal area.
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{
			Distress: handed.Emergency == "distress", Problem: handed.Problem, Airport: handed.EmergencyAirport,
		}})
	}
	return rec.Silent("center_coordination_recorded")
}

// handleDelivery is Center learning what became of something it said.
//
// A level, an arrival or a direct the aircraft never received was never given,
// so it is withdrawn.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if alert := state.TerrainAlert; alert != nil && alert.ID == result.TransmissionID && !result.Delivered {
		rec.Add(eventTerrainUnheard, struct{}{})
	}
	answerUnheard(rec, state, result)
	if state.HandedID != "" && state.HandedID == result.TransmissionID {
		rec.Add(eventHandoffSettled, handoffSettled{At: input.Since(), Delivered: result.Delivered})
	}
	if !result.Delivered && state.saidAgain(result.TransmissionID) {
		// The pilot has it from the second time, or is about to.
		return rec.Silent("center_call_said_again_since")
	}
	if !result.Delivered && state.RouteBefore != nil && state.RouteBefore.ID == result.TransmissionID {
		// An arrival or a direct the pilot never heard, with any level said in
		// the same words, is worked out again on the next report.
		rec.Add(eventRouteWithdrawn, altitudeWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		return rec.Silent("center_route_not_delivered", readbacks.Cancel(result.TransmissionID))
	}
	if outcome, settled, err := reminderResult(rec, state, input); settled || err != nil {
		return outcome, err
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	if result.Delivered && clearedHere(state, result.TransmissionID) &&
		(state.Assigned == nil || state.Assigned.ID != result.TransmissionID) {
		// An arrival or a direct has played. It is confirmed here because the
		// readback reminder waits for that. A level said in the same
		// transmission is confirmed below, and the reducer marks both by ID.
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
	}
	if state.Assigned == nil || state.Assigned.ID != result.TransmissionID {
		return rec.Silent("center_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("center_altitude_delivered", restart...)
	}
	rec.Add(eventAltitudeWithdrawn, altitudeWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
	return rec.Silent("center_altitude_not_delivered", readbacks.Cancel(result.TransmissionID))
}

// clearedHere reports whether a transmission is the arrival or direct this
// position is waiting to hear read back.
func clearedHere(state State, id string) bool {
	return (state.ArrivalClearance != nil && state.ArrivalClearance.ID == id) ||
		(state.DirectClearance != nil && state.DirectClearance.ID == id)
}

// playedAwaitingReadback restarts the readback window where what has just
// played is still waiting to be read back: the window opens when the pilot has
// heard the words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	return readbacks.Played(result, at, state.Assigned.awaited(), state.ArrivalClearance.awaited(), state.DirectClearance.awaited())
}
