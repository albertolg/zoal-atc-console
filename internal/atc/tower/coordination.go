package tower

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller talking to Tower. Nothing here is a
// pilot's transmission, but a handoff on a shared channel can be answered to
// the pilot directly.
func (m *Module) handleCoordination(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: event.Kind})

	switch event.Kind {
	case coordinationGroundHandoff:
		return m.groundHandoff(ctx, rec, state, input, event)
	case coordinationApproachHandoff:
		return m.approachHandoff(ctx, rec, state, input, event)
	case coordinationWayHeld:
		return m.wayIsHeld(ctx, rec, state, input, event)
	case coordinationReleased:
		return m.releaseAnswered(ctx, rec, state, input, event)
	case coordinationEmergencyTraffic:
		return m.emergencyTraffic(ctx, rec, state, input, event)
	default:
		return rec.Silent("tower_coordination_recorded")
	}
}

// groundHandoff is Ground saying an aircraft is on its way to this frequency.
// It authorizes nothing. It carries the runway the aircraft is holding short
// of, so the pilot's first call does not have to say it again.
func (m *Module) groundHandoff(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	runway, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleGround {
		return rec.Silent("tower_coordination_recorded")
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_coordination_recorded")
	}
	on, resolved := runwayFor(surface, State{}, runway, "")
	if !resolved {
		// Tower cannot find the runway, so it cannot take the aircraft. Ground
		// is waiting for an answer, and silence would leave the aircraft at a
		// hold line with no controller.
		return m.answerHandoff(rec, input, coordinationHandoffRefused, runway,
			"tower_handoff_refused")
	}
	// Taking the aircraft is working it again (FAA JO 7110.65 2-1-14: the
	// receiving controller has it once it accepts). A hand-back still on record
	// from an earlier crossing would otherwise leave the pilot at the runway
	// with no way to say they are ready.
	takeBack(rec, state, contract.RoleGround)
	// Why the aircraft is coming decides what is recorded. A departure stays; a
	// crossing is put over the pavement and given back. A crossing's runway
	// must not become ExpectedRunway, which is the runway the aircraft departs
	// from and is passed on to Departure. saidRunway reads Crossing.Runway
	// while a crossing is in progress.
	purpose, destination := coordinatedPurpose(event)
	intersection, another := coordinatedIntersection(event), coordinatedAnotherCrossing(event)
	switch {
	case purpose == handoffForCrossing:
		rec.Add(eventCrossingExpected, crossingExpected{
			Runway: on.spoken, Destination: destination, Intersection: intersection,
			AnotherCrossing: another, Passing: coordinatedPassing(event), Lender: event.FromStation,
		})
	case !samePavement(state.ExpectedRunway, on.spoken) || intersection != state.ExpectedIntersection:
		rec.Add(eventExpectedRunway, expectedRunway{Runway: on.spoken, Intersection: intersection})
	}
	// On this position's own channel the two positions are one controller. The
	// pilot's next call is not a first contact, and a pilot at the hold line
	// asking for the runway is answered now, through the same functions and
	// checks as their own call here.
	shared, ready := coordinatedShared(event)
	if shared && !state.ContactEstablished {
		rec.Add(eventContactEstablished, contactEstablished{Callsign: input.Flight.Callsign})
	}
	if shared && ready {
		rec.coordinate(coordinationHandoffAccepted, contract.RoleGround, runwayCoordination{
			Runway: on.spoken, Callsign: input.Flight.Callsign,
		})
		next := state
		next.ContactEstablished = true
		if purpose == handoffForCrossing {
			next.Crossing = &Crossing{
				Runway: on.spoken, Destination: destination, Intersection: intersection,
				AnotherCrossing: another, Passing: coordinatedPassing(event), Lender: event.FromStation,
			}
			return m.cross(ctx, rec, next, input, on.spoken)
		}
		next.ExpectedRunway, next.ExpectedIntersection = on.spoken, intersection
		return m.departure(ctx, rec, next, input, judgement{
			Intent: intentDepartureRequest, Confidence: 1, Slots: contract.Slots{"runway": on.spoken},
		})
	}
	// FAA JO 7110.65 2-1-14 transfers communications only after the receiving
	// controller has the aircraft, so Ground waits for this answer before it
	// tells the pilot to change frequency.
	return m.answerHandoff(rec, input, coordinationHandoffAccepted, on.spoken,
		"tower_expects_this_aircraft")
}

// coordinatedShared reports whether Ground is on this position's own channel,
// and whether the pilot is asking for the runway now.
func coordinatedShared(event contract.CoordinationEvent) (bool, bool) {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return false, false
	}
	return payload.SameFrequency, payload.SameFrequency && payload.Ready
}

// approachHandoff is Approach sending an arrival on, cleared for an approach to
// a runway. That is the runway the arrival lands on, whatever the field's
// runway in use is, and the pilot's first call here does not have to name it.
func (m *Module) approachHandoff(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	runway, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleApproach {
		return rec.Silent("tower_coordination_recorded")
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_coordination_recorded")
	}
	on, resolved := runwayFor(surface, State{}, runway, "")
	if !resolved {
		return rec.Silent("tower_coordination_recorded")
	}
	takeBack(rec, state, contract.RoleApproach)
	var cleared struct {
		Approach string `json:"approach"`
	}
	_ = json.Unmarshal(event.Payload, &cleared)
	if contract.NormalizeRunway(state.ExpectedRunway) != contract.NormalizeRunway(on.spoken) ||
		(cleared.Approach != "" && cleared.Approach != state.ExpectedApproach) {
		rec.Add(eventExpectedRunway, expectedRunway{Runway: on.spoken, Approach: cleared.Approach})
	}
	return rec.Silent("tower_expects_this_arrival")
}

// takeBack records an aircraft this position had handed on coming back to it.
func takeBack(rec *recorder, state State, from contract.Role) {
	if state.HandedTo != "" {
		rec.Add(eventHandoffTaken, handoffTaken{From: from})
	}
}

// answerHandoff tells Ground whether this position has the aircraft. It carries
// the runway back so Ground can match the answer to the handoff it made.
func (m *Module) answerHandoff(rec *recorder, input contract.Input, kind, runway, reason string) (contract.Outcome, error) {
	rec.coordinate(kind, contract.RoleGround, runwayCoordination{
		Runway: runway, Callsign: input.Flight.Callsign,
	})
	return rec.Silent(reason)
}

// coordinatedPurpose is why Ground handed the aircraft over, and where its taxi
// was going when it did. An unreadable or absent purpose is a departure: a
// crossing assumed by mistake would put an aircraft over a runway unasked.
func coordinatedPurpose(event contract.CoordinationEvent) (string, string) {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return handoffForDeparture, ""
	}
	if payload.Purpose != handoffForCrossing {
		return handoffForDeparture, ""
	}
	return handoffForCrossing, payload.Destination
}

// coordinatedIntersection is the intersection departure the pilot asked Ground
// for, or empty for the full length.
func coordinatedIntersection(event contract.CoordinationEvent) string {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(payload.Intersection))
}

// coordinatedAnotherCrossing is whether Ground's route goes over another runway
// after this one, or nil where it does not say.
func coordinatedAnotherCrossing(event contract.CoordinationEvent) *bool {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return nil
	}
	return payload.AnotherCrossing
}

func coordinatedRunway(event contract.CoordinationEvent) (string, bool) {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return "", false
	}
	if contract.NormalizeRunway(payload.Runway) == "" {
		return "", false
	}
	return payload.Runway, true
}

// handleDelivery is Tower learning what became of something it said. A
// clearance the aircraft never received was never issued, so its runway is
// released: holding it for a pilot who did not hear would stop everybody else.
func (m *Module) handleDelivery(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if alert := state.TerrainAlert; alert != nil && alert.ID == result.TransmissionID && !result.Delivered {
		rec.Add(eventTerrainUnheard, struct{}{})
	}
	if beside := state.Beside; beside != nil && beside.ID == result.TransmissionID {
		if result.Delivered {
			rec.Add(eventHoldBesideHeard, besideHeard{At: input.Since(), Turns: input.Flight.TurnsCaptured})
		} else {
			// Said again on the next report, if it is still rolling out.
			rec.Add(eventHoldBesideUnheard, struct{}{})
		}
	}
	if out, ours, err := m.crossingDelivered(ctx, rec, state, input, result); ours || err != nil {
		return out, err
	}
	if out, ours, err := departureCancellationDelivered(rec, state, result); ours || err != nil {
		return out, err
	}
	if outcome, settled, err := reminderResult(rec, state, input); settled || err != nil {
		return outcome, err
	}
	if outcome, settled, err := standingAsked(rec, state, input); settled || err != nil {
		return outcome, err
	}
	if out, ours, err := rec.earlierPlayed(input, state.Clearance, result); ours || err != nil {
		return out, err
	}
	if out, ours, err := rec.notPlayedAfterAsking(state.Clearance, result); ours || err != nil {
		return out, err
	}
	if out, ours, err := groundCallResult(rec, state, result); ours || err != nil {
		return out, err
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	if state.Clearance == nil || state.Clearance.ID != result.TransmissionID {
		return rec.Silent("tower_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("tower_clearance_delivered", restart...)
	}
	if state.Clearance.Heard {
		// Read back, or played before: the pilot has it.
		return rec.Silent("tower_clearance_already_heard")
	}
	if state.Clearance.Repeats > 0 || result.Reason == contract.DeliveryStale {
		// Said before with nothing heard of it, so the pilot may have it, or left
		// unsaid while the channel was busy. The runway stays theirs, and the next
		// report decides what to say.
		rec.Add(eventClearanceUnresolved, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("tower_clearance_unresolved", readbacks.Cancel(result.TransmissionID))
	}
	rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{
		ID: result.TransmissionID, Reason: result.Reason,
	})
	if state.HoldsPavement != "" && samePavement(state.HoldsPavement, state.Clearance.Pavement) &&
		m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{
			Pavement: state.HoldsPavement, Reason: "clearance_not_delivered",
		})
	}
	return rec.Silent("tower_clearance_not_delivered", readbacks.Cancel(result.TransmissionID))
}

// playedAwaitingReadback restarts the readback window where what has just
// played is still waiting to be read back: the window opens when the pilot has
// heard the words (contract.ReadbackClock.Played).
func playedAwaitingReadback(state State, result contract.DeliveryResult, at time.Time) []contract.TimerChange {
	crossing := ""
	if state.Crossing != nil {
		crossing = state.Crossing.Issued
	}
	return readbacks.Played(result, at, state.Clearance.awaited(), crossing)
}
