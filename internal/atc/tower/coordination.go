package tower

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller talking to Tower.
//
// One thing arrives here that matters: Ground asking to put an aircraft across
// a runway. Ground owns no pavement, so this is the only path from a hold short
// to a crossing, and the answer is Tower's alone. Nothing about it reaches the
// pilot from here — Ground does the talking, on the frequency the pilot is
// actually listening to.
func (m *Module) handleCoordination(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: event.Kind})

	switch event.Kind {
	case coordinationGroundHandoff:
		return m.groundHandoff(ctx, rec, state, input, event)
	case coordinationApproachHandoff:
		return m.approachHandoff(ctx, rec, state, input, event)
	case coordinationReleased:
		return m.releaseAnswered(ctx, rec, state, input, event)
	case coordinationEmergencyTraffic:
		return m.emergencyTraffic(ctx, rec, state, input, event)
	default:
		return rec.Silent("tower_coordination_recorded")
	}
}

// groundHandoff is Ground saying an aircraft is on its way to this frequency.
// It authorizes nothing and it is not a clearance to anywhere: what it carries
// is the runway the aircraft is holding short of, so the pilot's first call
// here does not have to say it again.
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
		// Tower cannot find the runway Ground is sending this aircraft to, so
		// it is not in a position to take it. Saying so is the point: Ground is
		// waiting to hear, and silence would leave an aeroplane at a hold short
		// for a controller that never agreed to work it.
		return m.answerHandoff(rec, input, coordinationHandoffRefused, runway,
			"tower_handoff_refused")
	}
	// Taking the aircraft is working it again (FAA JO 7110.65 2-1-14: the
	// receiving controller has it once it accepts). A hand-back still on record
	// from the crossing that brought it here — "contact Ground" on the far
	// side of 14 — would otherwise have this position believe the aircraft is
	// somebody else's while the pilot sits at its runway, and offer them no
	// way to say they are ready.
	takeBack(rec, state, contract.RoleGround)
	// Why the aircraft is coming, which decides everything this position does
	// with it afterwards. A departure stays; a crossing is put over the
	// pavement and given back.
	//
	// It is read before anything is recorded, and that ordering is the fix.
	// ExpectedRunway is the runway this position will launch the aircraft from,
	// and a crossing handoff does not name one: its runway is a runway in the
	// way of somewhere else. Recording it anyway meant an aeroplane that
	// crossed 15L on its way to 05 left this position expecting to depart it
	// from 15L — so the pilot who then called for departure was worked on the
	// runway they had just been crossed over, and Departure took its own
	// departure runway from the handoff that followed and chose the wrong
	// runway transition of the SID. One field, three positions wrong.
	//
	// Nothing needs it during a crossing. `saidRunway` prefers
	// `Crossing.Runway`, which is the end Ground asked about and is expecting
	// back.
	purpose, destination := coordinatedPurpose(event)
	intersection := coordinatedIntersection(event)
	switch {
	case purpose == handoffForCrossing:
		rec.Add(eventCrossingExpected, crossingExpected{
			Runway: on.spoken, Destination: destination, Intersection: intersection,
			Lender: event.FromStation,
		})
	case !samePavement(state.ExpectedRunway, on.spoken) || intersection != state.ExpectedIntersection:
		rec.Add(eventExpectedRunway, expectedRunway{Runway: on.spoken, Intersection: intersection})
	}
	// On this position's own channel the two are one controller (G69, T40).
	// The pilot has been talking to it all along, so their next call is not a
	// first contact; and a pilot at the hold line asking for the runway is
	// answered now, as that controller would, rather than asked to say it
	// again. The answer is the one their own call would get: the same runway,
	// traffic and authority checks, from the same functions.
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
				Lender: event.FromStation,
			}
			return m.cross(ctx, rec, next, input, on.spoken)
		}
		next.ExpectedRunway, next.ExpectedIntersection = on.spoken, intersection
		return m.departure(ctx, rec, next, input, judgement{
			Intent: intentDepartureRequest, Confidence: 1, Slots: contract.Slots{"runway": on.spoken},
		})
	}
	// Accepted, and said out loud. FAA JO 7110.65 2-1-14 transfers
	// communications after the receiving controller has the aircraft, not
	// before, and until this answer existed Ground told the pilot to change
	// frequency and found out afterwards whether anybody was there.
	return m.answerHandoff(rec, input, coordinationHandoffAccepted, on.spoken,
		"tower_expects_this_aircraft")
}

// coordinatedShared is Ground on this position's own channel, and the pilot
// asking for the runway now.
func coordinatedShared(event contract.CoordinationEvent) (bool, bool) {
	var payload runwayCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return false, false
	}
	return payload.SameFrequency, payload.SameFrequency && payload.Ready
}

// approachHandoff is Approach sending an arrival on, cleared for an approach to
// a runway. That runway is the one the arrival is landing on, and the pilot's
// first call here — "with you on final" — does not have to say it.
//
// Into Cincinnati Approach cleared AC21 for the ILS 18L and handed it over; the
// handoff named 18L and nothing here read it, so "Cincinnati Tower, Air Canada
// 21, with you on final" was cleared to land on runway two seven, the field's
// runway in use, and the pilot had to say 18L to get the right clearance (T27).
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

// answerHandoff tells Ground whether this position has the aircraft.
//
// It carries the runway back, because Ground asked about one and an answer that
// did not say which would be an answer to whichever handoff arrived last.
func (m *Module) answerHandoff(rec *recorder, input contract.Input, kind, runway, reason string) (contract.Outcome, error) {
	rec.coordinate(kind, contract.RoleGround, runwayCoordination{
		Runway: runway, Callsign: input.Flight.Callsign,
	})
	return rec.Silent(reason)
}

// coordinatedPurpose is why Ground handed the aircraft over, and where its
// taxi was going when it did.
//
// An unreadable or absent purpose is a departure. That is what every handoff
// meant before a crossing could be one, and reading silence as a crossing would
// have this position put an aeroplane over a runway and hand it back to a
// controller expecting to have transferred it.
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

// handleDelivery is Tower learning what became of something it said.
//
// A clearance the aircraft never received was never issued, and the runway goes
// back with it. That is the whole reason the authority is a separate fact from
// the clearance: a pilot who did not hear "cleared for takeoff" is not on the
// runway, and holding it for them would stop everybody else.
func (m *Module) handleDelivery(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if alert := state.TerrainAlert; alert != nil && alert.ID == result.TransmissionID && !result.Delivered {
		rec.Add(eventTerrainUnheard, struct{}{})
	}
	restart := playedAwaitingReadback(state, result, input.Since())
	// A crossing is this position's own transmission now, so an undelivered one
	// is this position's to undo. The pilot never heard "cross", so they are
	// still at the line and the pavement is held for something that is not
	// going to happen — two minutes of a runway nobody else can be given, for
	// an aeroplane that has not moved.
	if state.Crossing != nil && state.Crossing.Issued == result.TransmissionID {
		if result.Delivered {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
			return rec.Silent("tower_crossing_delivered", restart...)
		}
		rec.Add(eventCrossingWithdrawn, crossingWithdrawn{
			Runway: state.Crossing.Runway, Reason: result.Reason,
		})
		if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
			rec.Add(eventRunwayReleased, runwayReleased{
				Pavement: state.HoldsPavement, Reason: "crossing_not_delivered",
			})
		}
		return rec.Silent("tower_crossing_not_delivered", readbacks.Cancel(result.TransmissionID))
	}
	if state.Clearance == nil || state.Clearance.ID != result.TransmissionID {
		return rec.Silent("tower_delivery_result_recorded", restart...)
	}
	if result.Delivered {
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
		return rec.Silent("tower_clearance_delivered", restart...)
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
