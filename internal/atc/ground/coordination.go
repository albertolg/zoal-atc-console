package ground

import (
	"context"
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller answering Ground.
//
// Everything here is treated as a request from a peer and not as an order.
// Ground checks who sent it, what it is about, and whether Ground asked, before
// anything reaches a pilot: an unsolicited approval must never be enough to put
// an aircraft on a runway.
func (m *Module) handleCoordination(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	rec.Add(eventCoordinationSeen, coordinationSeen{Kind: event.Kind})

	switch event.Kind {
	case coordinationTowerHandoff:
		return m.backFromTower(ctx, rec, state, input, event)
	case coordinationTaxiComplete:
		return m.keptByTower(rec, state, event)
	case coordinationHandoffAccepted:
		return m.handoffAccepted(ctx, rec, state, input, event)
	case coordinationHandoffRefused:
		return m.handoffRefused(rec, state, event)
	default:
		return rec.Silent("ground_coordination_recorded")
	}
}

// handoffAccepted is Tower saying it has the aircraft, which is the moment the
// pilot may be told to go there.
func (m *Module) handoffAccepted(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	runway, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleTower {
		return rec.Silent("ground_coordination_recorded")
	}
	if state.AwayAtTower != "" || state.OfferedToTower == "" {
		// Already away being crossed, or this answers an offer this console
		// never made. Neither is a reason to move anybody.
		return rec.Silent("ground_handoff_not_outstanding")
	}
	if state.HandedToTower && state.OfferedPurpose != handoffForCrossing {
		// Gone. A second departure transfer for an aircraft this position has
		// already finished with moves nobody.
		return rec.Silent("ground_handoff_not_outstanding")
	}
	// A crossing offer is answered even where this position believes it has
	// already transferred the aircraft, and that is a deliberate asymmetry.
	//
	// The two cannot both be true of an aeroplane Ground is working: a crossing
	// offer means an unfinished taxi, and a transfer means there is none. Where
	// they disagree, something has carried over — a console rebuilt mid-flight
	// was how it happened — and the offer is the newer fact. Refusing it
	// deadlocks the aircraft at a hold line with nothing able to release it;
	// honouring it sends a pilot to a position that has them either way.
	if !samePavement(nil, runway, state.OfferedToTower) {
		// An answer about a different runway is an answer to a different
		// handoff.
		return rec.Silent("ground_handoff_not_outstanding")
	}
	return m.sendToTower(ctx, rec, state, input, state.OfferedToTower)
}

// handoffRefused is Tower saying it cannot take the aircraft.
//
// The aeroplane stays where it is, holding short, which is where Ground put it
// and the only place it is safe. Nothing is said to the pilot: they were never
// told they were going anywhere.
func (m *Module) handoffRefused(rec *recorder, state State, event contract.CoordinationEvent) (contract.Outcome, error) {
	if event.From != contract.RoleTower || state.OfferedToTower == "" {
		return rec.Silent("ground_coordination_recorded")
	}
	rec.Add(eventHandoffRefused, handoffRefused{
		Runway: state.OfferedToTower, Reason: coordinatedReason(event),
	})
	return rec.Silent("ground_handoff_refused",
		cancelHandoffTimer(state.OfferedToTower))
}

// backFromTower is Tower giving the aircraft back with the runway behind it.
//
// This is the far side of a crossing. Ground lent the aeroplane out at a hold
// line, Tower put it across the pavement it owns and said the words itself, and
// what comes back is a taxi with its middle missing. Picking it up is this
// position's whole job here: the destination has not changed and the route has
// not changed, only how much of it is left.
//
// Nothing is issued that was not already issued. The instruction the pilot read
// back is still the instruction; what is said is the remainder of it, and where
// it stops next.
func (m *Module) backFromTower(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	crossed, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleTower {
		return rec.Silent("ground_handback_not_understood")
	}
	if state.AwayAtTower == "" || !samePavement(nil, crossed, state.AwayAtTower) {
		// This position did not lend the aircraft out, or lent it out for a
		// different runway. An aeroplane handed back to a controller that was
		// not expecting it is not one to start issuing taxi instructions to.
		return rec.Silent("ground_no_aircraft_away_at_tower")
	}
	if state.Taxi == nil {
		// Across a runway with no taxi to resume. Nothing to say and nothing
		// to invent: the pilot has been given back and can ask.
		rec.Add(eventTaxiResumed, taxiResumed{Crossed: crossed})
		return rec.Silent("ground_no_taxi_to_resume")
	}
	field, issue := m.field(ctx, input)
	if field == nil {
		// Without the diagram Ground cannot say what is left of the route or
		// what the aircraft meets next, and a resumed taxi built blind could
		// run to another runway.
		rec.Add(eventSurfaceUnavailable, surfaceUnavailable{Airport: input.Station.Facility, Reason: issue})
		rec.Add(eventTaxiResumed, taxiResumed{Crossed: crossed})
		return rec.Silent("ground_surface_unavailable")
	}

	next := nextHoldAfter(field, state, crossed)
	callsign := input.Flight.Callsign
	words := continueTaxiWords(callsign, *state.Taxi, next)
	rec.Add(eventTaxiResumed, taxiResumed{
		Crossed: crossed, NextHoldShort: next,
		TransmissionID: input.TransmissionID(), Phrase: contract.PhraseOf(words),
		IssuedAtTurn: input.Flight.TurnsCaptured,
		Unspoken:     !input.OnFrequency(),
	})
	if !input.OnFrequency() {
		// Handed back and not listening here yet. The taxi is resumed on the
		// board either way, because the aircraft is Ground's again whether or
		// not it has finished changing frequency; what is not done is the
		// telling, and the pilot has the instruction they read back.
		return rec.Silent("aircraft_not_addressable_on_ground_frequency")
	}
	return rec.instruct(input, contract.CategoryInstruction, words, state.Taxi.taxiElements(next),
		readbackTimer(input.TransmissionID(), input.Since(), words))
}

// keptByTower is Tower keeping an aircraft this position lent it to cross a
// runway, because the runway it was taxiing to is the next one and it has
// been told to hold short there. Out of Incheon, crossing 33L for 33R, Tower
// sent it back here at the 33R hold line and this position sent it straight
// back (T32). Nothing is said: the pilot is on Tower's frequency and stays
// there. The taxi is over and the aircraft is Tower's.
func (m *Module) keptByTower(rec *recorder, state State, event contract.CoordinationEvent) (contract.Outcome, error) {
	crossed, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleTower {
		return rec.Silent("ground_handback_not_understood")
	}
	if state.AwayAtTower == "" || !samePavement(nil, crossed, state.AwayAtTower) {
		return rec.Silent("ground_no_aircraft_away_at_tower")
	}
	destination := crossed
	if state.Taxi != nil && state.Taxi.Destination != "" {
		destination = state.Taxi.Destination
	}
	rec.Add(eventHandedToTower, handedToTower{Runway: destination, Purpose: handoffForDeparture})
	return rec.Silent("ground_aircraft_kept_by_tower_to_depart")
}

// nextHoldAfter is where the aircraft stops once it is across this runway.
//
// The route already committed to is walked again from the hold it is leaving,
// because a field can have two runways on one taxi route and clearing an
// aircraft across the first says nothing about the second.
func nextHoldAfter(field *diagram, state State, crossed string) string {
	if state.Taxi == nil {
		return ""
	}
	instruction := *state.Taxi
	remaining := remainingPath(field, instruction, crossed)
	if len(remaining) == 0 {
		if instruction.DestinationRunway {
			return instruction.Destination
		}
		return ""
	}
	// Holds for the runway being crossed are skipped: a diagram may carry one
	// on each side of the pavement, and stopping an aircraft again immediately
	// after clearing it across is not what Tower just approved.
	for _, id := range nodeIDs(remaining[0].From, remaining)[1:] {
		node, found := field.nodes[id]
		if !found || node.Kind != contract.SurfaceRunwayHold || samePavement(field, node.Runway, crossed) {
			continue
		}
		if id == instruction.DestinationNode {
			break
		}
		return field.flowEnd(node.Runway, instruction.Flow)
	}
	if arrival, found := field.nodes[instruction.DestinationNode]; found && arrival.Kind == contract.SurfaceRunwayHold {
		return field.flowEnd(arrival.Runway, instruction.Flow)
	}
	return ""
}

// remainingPath is the committed route from the hold the aircraft is leaving to
// where it was sent.
func remainingPath(field *diagram, instruction TaxiInstruction, crossed string) []contract.SurfaceEdge {
	start := -1
	for i, id := range instruction.Path {
		node, found := field.nodes[id]
		if found && node.Kind == contract.SurfaceRunwayHold && samePavement(field, node.Runway, crossed) {
			start = i
			break
		}
	}
	if start < 0 || start >= len(instruction.Path)-1 {
		return nil
	}
	var remaining []contract.SurfaceEdge
	for i := start; i < len(instruction.Path)-1; i++ {
		taxiway, known := field.taxiwayBetween(instruction.Path[i], instruction.Path[i+1])
		if !known {
			return nil
		}
		remaining = append(remaining, contract.SurfaceEdge{
			From: instruction.Path[i], To: instruction.Path[i+1], Taxiway: taxiway,
		})
	}
	return remaining
}

func coordinatedRunway(event contract.CoordinationEvent) (string, bool) {
	var payload crossingCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return "", false
	}
	if contract.NormalizeRunway(payload.Runway) == "" {
		// A coordination message that does not name a runway cannot be acted
		// on. Guessing which one it meant is how an aircraft is cleared across
		// the wrong pavement.
		return "", false
	}
	return payload.Runway, true
}

func coordinatedReason(event contract.CoordinationEvent) string {
	var payload crossingCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return ""
	}
	return payload.Reason
}

// handleDelivery is Ground learning what became of something it said.
//
// This is where semantic state stops being optimistic. An instruction the
// aircraft never received was never issued, and everything Ground believed
// because of it goes with it.
func (m *Module) handleDelivery(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)

	switch {
	case !result.Delivered && state.Correction != nil && state.Correction.ID == result.TransmissionID:
		// A pilot who was not told they are off their route does not know there
		// is anything to call about, so waiting for their call would leave them
		// there. The instruction they do have goes back on the record, the next
		// report finds them off it and the correction is worked out again from
		// where they are. The pavement goes back and is taken again as any route
		// is; what somebody else was given meanwhile stays theirs.
		m.releaseRoute(ctx, input)
		rec.Add(eventTaxiWithdrawn, taxiWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		return rec.Silent("ground_route_correction_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case !result.Delivered && state.RouteWatch.AlertID == result.TransmissionID && state.RouteWatch.stopOutstanding():
		// The pilot did not hear it, so it was not said: the next report that
		// finds them still rolling at the runway says it.
		watch := state.RouteWatch
		watch.Runway, watch.AlertID, watch.Repeated = "", "", false
		rec.Add(eventRouteWatched, routeWatched{Watch: watch})
		return rec.Silent("ground_runway_alert_not_delivered")

	case state.Taxi != nil && state.Taxi.ID == result.TransmissionID:
		if result.Delivered {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
			// The clock the controller set when it decided was running while
			// the model thought, while the transmission queued, and while it
			// crossed to the aeroplane. This is the first moment the pilot
			// could have started hearing it, so it is the moment the window to
			// answer actually begins.
			return rec.Silent("ground_taxi_instruction_delivered",
				readbackTimer(result.TransmissionID, input.Since(), state.Taxi.Words()))
		}
		// The pilot never heard it, so the route was never issued and the
		// pavement it reserved belongs to nobody. Holding it would block other
		// aircraft on behalf of an instruction that does not exist.
		m.releaseRoute(ctx, input)
		rec.Add(eventTaxiWithdrawn, taxiWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		return rec.Silent("ground_taxi_instruction_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case state.Pushback != nil && state.Pushback.ID == result.TransmissionID && !result.Delivered:
		// A push nobody heard was never approved, and holds no pavement. A
		// held push the pilot did not hear is still held: it is approved
		// when the pavement clears, and that is said then.
		if state.Pushback.Approved {
			m.releaseRoute(ctx, input)
			rec.Add(eventPushbackWithdrawn, pushbackWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		}
		return rec.Silent("ground_pushback_not_delivered")

	default:
		return rec.Silent("ground_delivery_result_recorded")
	}
}
