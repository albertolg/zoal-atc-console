package departure

import (
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller talking to Departure.
//
// Tower sending an aircraft up is the one that carries anything: the runway it
// left from, which is what this controller says back to whoever takes it next.
// It authorizes nothing.
func (*Module) handleCoordination(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	if event.Kind == coordinationTowerHandoff && event.From == contract.RoleTower && state.HandedTo != "" {
		// Tower is sending up an aircraft this position already handed on:
		// that departure is over, and this is the next one. Out of CYUL for
		// KMIA the record still held the same aircraft's departure out of
		// CYUL for LOWW an hour before, at the same field, so the airport
		// rule (P25) did not clear it, and the check-in was answered with
		// that departure's "contact Montreal Center" (P28).
		rec.Add(eventNewDeparture, newDeparture{})
		state = State{SchemaVersion: state.SchemaVersion, Facility: state.Facility}
	}
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: event.Kind})

	if event.Kind != coordinationTowerHandoff || event.From != contract.RoleTower {
		return rec.Silent("departure_coordination_recorded")
	}
	var payload struct {
		Runway string `json:"runway"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.Runway == "" {
		return rec.Silent("departure_coordination_recorded")
	}
	if state.DepartureRunway == payload.Runway {
		return rec.Silent("departure_coordination_recorded")
	}
	rec.Add(eventExpectedFrom, expectedFrom{Runway: payload.Runway})
	return rec.Silent("departure_expects_this_aircraft")
}

// handleDelivery is Departure learning what became of something it said.
//
// A climb the aircraft never received was never issued: the pilot is level
// where they were, and this controller must believe the same thing they do.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if alert := state.TerrainAlert; alert != nil && alert.ID == result.TransmissionID && !result.Delivered {
		// Nobody heard it, so it is still to be said (terrain_alert.go).
		rec.Add(eventTerrainUnheard, struct{}{})
	}
	if speed := state.Speed; speed != nil && speed.ID == result.TransmissionID && !result.Delivered {
		// A speed the pilot never heard is not being flown.
		rec.Add(eventSpeedWithdrawn, vectorEnded{ID: result.TransmissionID})
		return rec.Silent("departure_speed_not_delivered", readbacks.Cancel(result.TransmissionID))
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	if result.Delivered && issuedHere(state, result.TransmissionID) &&
		(state.Climb == nil || state.Climb.ID != result.TransmissionID) {
		// A vector or a speed has played. Only a climb used to be recorded as
		// heard, and a reminder now waits for that, so without this a vector
		// nobody read back would never be asked about. A climb said in the same
		// transmission is confirmed below, and the reducer marks both by ID.
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
	}
	if state.Climb == nil || state.Climb.ID != result.TransmissionID {
		return rec.Silent("departure_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("departure_climb_delivered", restart...)
	}
	rec.Add(eventClimbWithdrawn, climbWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
	return rec.Silent("departure_climb_not_delivered", readbacks.Cancel(result.TransmissionID))
}

// issuedHere reports whether a transmission is the vector or speed this
// position is waiting to hear read back.
func issuedHere(state State, id string) bool {
	return (state.Vector != nil && state.Vector.ID == id) || (state.Speed != nil && state.Speed.ID == id)
}

// playedAwaitingReadback restarts the readback window where what has just
// played is still waiting to be read back: the window opens when the pilot has
// heard the words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	return readbacks.Played(result, at, state.Climb.awaited(), state.Vector.awaited(), state.Speed.awaited())
}
