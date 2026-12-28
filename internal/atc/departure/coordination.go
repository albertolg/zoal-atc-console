package departure

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination records a message from another controller. A tower handoff
// also carries the runway the aircraft left from. It authorizes nothing.
func (m *Module) handleCoordination(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	if event.Kind == coordinationTowerHandoff && event.From == contract.RoleTower && state.HandedTo != "" {
		// Tower is sending up an aircraft this position already handed on, so
		// that departure is over and this is the next one. The same field may
		// see the same aircraft depart twice, so a change of airport alone
		// would not clear the record.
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
	if state.DepartureRunway == payload.Runway && state.leftFrom(input.Station.Facility) && !state.SeenDeparting {
		m.watchDeparture(ctx, rec, state, input)
		return rec.Silent("departure_coordination_recorded")
	}
	rec.Add(eventExpectedFrom, expectedFrom{Runway: payload.Runway, Field: input.Station.Facility})
	state.DepartureRunway, state.DepartureField, state.SeenDeparting = payload.Runway, input.Station.Facility, false
	m.watchDeparture(ctx, rec, state, input)
	return rec.Silent("departure_expects_this_aircraft")
}

// handleDelivery is Departure learning what became of something it said. A
// climb the aircraft never received was never issued, and is withdrawn.
func (*Module) handleDelivery(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if alert := state.TerrainAlert; alert != nil && alert.ID == result.TransmissionID && !result.Delivered {
		// Nobody heard it, so it is still to be said (terrain_alert.go).
		rec.Add(eventTerrainUnheard, struct{}{})
	}
	if outcome, unsaid, err := separationResult(rec, state, input); unsaid || err != nil {
		return outcome, err
	}
	if speed := state.Speed; speed != nil && speed.ID == result.TransmissionID && !result.Delivered {
		// A speed the pilot never heard is not being flown.
		rec.Add(eventSpeedWithdrawn, vectorEnded{ID: result.TransmissionID})
		return rec.Silent("departure_speed_not_delivered", readbacks.Cancel(result.TransmissionID))
	}
	headings, headingLost := headingResult(rec, state, input)
	if headingLost && (state.Climb == nil || state.Climb.ID != result.TransmissionID) {
		return rec.Silent("departure_heading_not_delivered", headings...)
	}
	if outcome, settled, err := reminderResult(rec, state, input); settled || err != nil {
		return outcome, err
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	if result.Delivered && issuedHere(state, result.TransmissionID) &&
		(state.Climb == nil || state.Climb.ID != result.TransmissionID) {
		// A vector or a speed has played. It must be recorded as heard, because
		// the readback reminder waits for that. A climb said in the same
		// transmission is confirmed below, and the reducer marks both by ID.
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID,
			TookSeconds: callTook(state, result.TransmissionID, input.Since())})
	}
	if state.Climb == nil || state.Climb.ID != result.TransmissionID {
		return rec.Silent("departure_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID,
			TookSeconds: callTook(state, result.TransmissionID, input.Since())})
		return rec.Silent("departure_climb_delivered", restart...)
	}
	rec.Add(eventClimbWithdrawn, climbWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
	if headingLost {
		return rec.Silent("departure_climb_and_heading_not_delivered", headings...)
	}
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
