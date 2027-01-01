package ground

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handleCoordination is another controller answering Ground. A message is a
// request from a peer, not an order: Ground checks who sent it, what it is
// about and whether Ground asked before anything reaches a pilot, so an
// unsolicited approval cannot put an aircraft on a runway.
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
	case coordinationWayReturned:
		return m.wayReturned(ctx, rec, state, input, event)
	case coordinationWayWanted:
		return m.wayWanted(ctx, rec, state, input, event)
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
		// Already away being crossed, or an answer to an offer this console
		// never made.
		return rec.Silent("ground_handoff_not_outstanding")
	}
	if state.HandedToTower && state.OfferedPurpose != handoffForCrossing {
		// A repeated departure transfer for an aircraft already handed over.
		return rec.Silent("ground_handoff_not_outstanding")
	}
	// A crossing offer is answered even where the aircraft is already recorded
	// as transferred. The two contradict each other: a crossing offer means an
	// unfinished taxi, and a transfer means there is none. The offer is the
	// newer fact. Refusing it would leave the aircraft at a hold line with
	// nothing able to release it, and honouring it sends the pilot to a
	// position that has them either way.
	if !samePavement(nil, runway, state.OfferedToTower) {
		// This answers an offer for a different runway.
		return rec.Silent("ground_handoff_not_outstanding")
	}
	return m.sendToTower(ctx, rec, state, input, state.OfferedToTower)
}

// handoffRefused is Tower saying it cannot take the aircraft, which stays
// holding short. Nothing is said to the pilot, who was never told they were
// going anywhere.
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

// backFromTower is Tower giving the aircraft back after crossing it over a
// runway. The destination and route have not changed, so Ground issues nothing
// new: it says the remainder of the instruction the pilot already read back,
// and where it stops next.
func (m *Module) backFromTower(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	crossed, ok := coordinatedRunway(event)
	if !ok || event.From != contract.RoleTower {
		return rec.Silent("ground_handback_not_understood")
	}
	if arrived, just := landed(state, input, crossed); just {
		// The pilot is on the way to this frequency, and makes the first call.
		rec.Add(eventArrivalReceived, arrived)
		return rec.Silent("ground_arrival_received")
	}
	if state.AwayAtTower == "" || !samePavement(nil, crossed, state.AwayAtTower) {
		// Not lent out, or lent out for a different runway. Ground does not
		// issue taxi instructions to an aircraft it was not expecting back.
		return rec.Silent("ground_no_aircraft_away_at_tower")
	}
	if state.Taxi == nil {
		// Across a runway with no taxi to resume, so there is nothing to say.
		// The pilot can ask.
		rec.Add(eventTaxiResumed, taxiResumed{Crossed: crossed})
		return rec.Silent("ground_no_taxi_to_resume")
	}
	field, issue := m.field(ctx, input)
	if field == nil {
		// Without the diagram Ground cannot say what is left of the route, and
		// a resumed taxi could run to another runway.
		rec.Add(eventSurfaceUnavailable, surfaceUnavailable{Airport: input.Station.Facility, Reason: issue})
		rest := *state.Taxi
		rest.setHolds(holdsAfter(nil, state.Taxi, crossed))
		rec.Add(eventTaxiResumed, taxiResumed{Crossed: crossed, NextHoldShort: rest.HoldShort, Holds: rest.holds()})
		return rec.Silent("ground_surface_unavailable")
	}

	rest := *state.Taxi
	rest.setHolds(holdsAfter(field, state.Taxi, crossed))
	resumed := taxiResumed{Crossed: crossed, NextHoldShort: rest.HoldShort, Holds: rest.holds()}
	if again := rest.pastTheRunway(field, crossed); again != nil {
		rest.Taxi, resumed.Taxi = again, again
	}
	words := continueTaxiWords(input.Flight.Callsign, rest, runwaysOf(rest.holds()))
	resumed.TransmissionID, resumed.Phrase = input.TransmissionID(), contract.PhraseOf(words)
	resumed.IssuedAtTurn, resumed.At, resumed.Unspoken = input.Flight.TurnsCaptured, input.Since(), !input.OnFrequency()
	rec.Add(eventTaxiResumed, resumed)
	if !input.OnFrequency() {
		// Handed back but not on this frequency yet. The taxi is resumed in
		// state because the aircraft is Ground's again, but nothing is said:
		// the pilot has the hold shorts still ahead from the route they read
		// back.
		return rec.Silent("aircraft_not_addressable_on_ground_frequency")
	}
	return rec.instruct(input, contract.CategoryInstruction, words, rest.taxiElements(),
		readbackTimer(input.TransmissionID(), input.Since(), words))
}

// keptByTower is Tower keeping an aircraft this position lent it to cross a
// runway, because the runway it was taxiing to is the next one and it has been
// told to hold short there. The pilot stays on Tower's frequency, so nothing is
// said. The taxi is over and the aircraft is Tower's.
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

func coordinatedRunway(event contract.CoordinationEvent) (string, bool) {
	var payload crossingCoordination
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return "", false
	}
	if contract.NormalizeRunway(payload.Runway) == "" {
		// Guessing which runway was meant could clear an aircraft across the
		// wrong one.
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

// handleDelivery is Ground learning what became of something it said. An
// instruction the aircraft never received was never issued, and everything
// Ground recorded because of it is withdrawn.
func (m *Module) handleDelivery(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	result := rec.Delivery(eventDeliveryRecorded, input)
	if outcome, settled, err := reminderResult(rec, state, input); settled || err != nil {
		return outcome, err
	}

	switch {
	case !result.Delivered && state.saidAgain(result.TransmissionID):
		// The pilot has it from the second time, or is about to.
		return rec.Silent("ground_taxi_said_again_since")

	case !result.Delivered && state.Correction != nil && state.Correction.ID == result.TransmissionID:
		// A pilot who was not told they are off their route will not call about
		// it. The previous instruction goes back on the record, and the next
		// report finds them off it and works the correction out again from
		// where they are. The pavement is released and taken again as for any
		// route.
		m.releaseRoute(ctx, input)
		rec.Add(eventTaxiWithdrawn, taxiWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		return rec.Silent("ground_route_correction_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case !result.Delivered && state.RouteWatch.AlertID == result.TransmissionID && state.RouteWatch.stopOutstanding():
		// The pilot did not hear it, so the next report that finds them still
		// rolling at the runway says it again.
		watch := state.RouteWatch
		watch.Runway, watch.AlertID, watch.Repeated, watch.HeldSince = "", "", false, time.Time{}
		rec.Add(eventRouteWatched, routeWatched{Watch: watch})
		return rec.Silent("ground_runway_alert_not_delivered")

	case !result.Delivered && state.AlertID != "" && state.AlertID == result.TransmissionID:
		// Never told to stop, so the next report that finds them there tells them.
		watch := state.RouteWatch
		watch.HeldSince = time.Time{}
		rec.Add(eventRouteWatched, routeWatched{Watch: watch})
		rec.Add(eventIncursionCleared, incursionCleared{Runway: state.AlertedRunway})
		return rec.Silent("ground_runway_alert_not_delivered")

	case state.HandedID != "" && state.HandedID == result.TransmissionID:
		rec.Add(eventHandoffSettled, handoffSettled{
			At: input.Since(), Delivered: result.Delivered, Unsaid: result.Reason == contract.DeliveryStale,
		})
		return rec.Silent("ground_contact_tower_settled")

	case state.HoldID != "" && state.HoldID == result.TransmissionID:
		// The next report sends the aircraft on where the way is clear, or stops
		// it again where it was not heard and the aircraft is still closing.
		rec.Add(eventHoldSettled, holdSettled{
			Delivered: result.Delivered, Unsaid: result.Reason == contract.DeliveryStale,
		})
		return rec.Silent("ground_hold_settled")

	case !result.Delivered && state.RouteWatch.ContinueID == result.TransmissionID:
		// Still holding, and said again on the next report.
		watch := state.RouteWatch
		watch.HeldSince, watch.ContinueID = input.Since(), ""
		rec.Add(eventRouteWatched, routeWatched{Watch: watch})
		return rec.Silent("ground_continue_not_delivered")

	case result.Reason == contract.DeliveryStale && !result.Delivered && state.ResumedID != "" &&
		state.ResumedID == result.TransmissionID && state.ResumedFrom == "" && state.Taxi != nil && state.SpacingHeld == "":
		// The answer to a pilot who reported traffic (sendFirst). Said again on the next
		// report, if it is still first.
		owed := state.SentOnOwed
		if owed.IsZero() {
			owed = input.Since().Add(-trafficFreshness)
		}
		rec.Add(eventSentOnSettled, sentOnSettled{Owed: owed})
		return rec.Silent("ground_continue_taxi_not_said")

	case result.Delivered && state.ResumedID != "" && state.ResumedID == result.TransmissionID && !state.SentOnOwed.IsZero():
		rec.Add(eventSentOnSettled, sentOnSettled{})
		return rec.Silent("ground_continue_taxi_settled")

	case !result.Delivered && state.ResumedID == result.TransmissionID && state.ResumedFrom != "" &&
		state.Taxi != nil && state.SpacingHeld == "":
		// The pilot is still holding, having read the hold back. Said again on
		// the next report that finds room.
		rec.Add(eventSpacingHeld, spacingHeld{TrackID: state.ResumedFrom, Merge: state.ResumedMerge, At: input.Since()})
		// The way had been clear for long enough when that was decided.
		rec.Add(eventWayClear, wayClear{Since: input.Since().Add(-clearFor)})
		rec.Add(eventHoldReadBack, holdReadBack{})
		return rec.Silent("ground_continue_taxi_not_delivered")

	case state.Taxi != nil && state.Taxi.ID == result.TransmissionID:
		if result.Delivered {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: result.TransmissionID})
			// The readback window opens at delivery, the first moment the pilot
			// could have heard the instruction, rather than when it was
			// decided.
			return rec.Silent("ground_taxi_instruction_delivered",
				readbackTimer(result.TransmissionID, input.Since(), state.Taxi.Words()))
		}
		// The pilot never heard it, so the route was never issued and its
		// pavement must not block other aircraft.
		m.releaseRoute(ctx, input)
		rec.Add(eventTaxiWithdrawn, taxiWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		if result.Reason == contract.DeliveryStale && !state.HandedToTower {
			// Overruled in line by an alert, to a pilot who is listening. They hold
			// where it stopped them, so the request is kept and answered from there.
			rec.Add(eventTaxiHeldForTraffic, taxiHeldForTraffic{Why: "overruled_by_an_alert", Conversation: TaxiConversation{
				Requested: true, Destination: destinationSlot(*state.Taxi), UpdatedAt: input.Since(),
			}})
			if state.OfferedToTower != "" {
				// It has no way on from the runway to be let across for.
				rec.Add(eventHandoffWithdrawn, handoffWithdrawn{Runway: state.OfferedToTower, Reason: result.Reason})
			}
		}
		return rec.Silent("ground_taxi_instruction_not_delivered",
			cancelReadbackTimer(result.TransmissionID))

	case state.Pushback != nil && state.Pushback.ID == result.TransmissionID && !result.Delivered:
		// A push nobody heard was never approved and holds no pavement. A held
		// push stays held even if the pilot did not hear so: its approval is
		// said when the pavement clears.
		if state.Pushback.Approved {
			m.releaseRoute(ctx, input)
			rec.Add(eventPushbackWithdrawn, pushbackWithdrawn{ID: result.TransmissionID, Reason: result.Reason})
		}
		return rec.Silent("ground_pushback_not_delivered")

	default:
		return rec.Silent("ground_delivery_result_recorded")
	}
}
