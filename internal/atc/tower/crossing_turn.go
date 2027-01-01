package tower

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The turn of an aircraft waiting to cross between departures.
//
// A departure lines up as the one before it rolls, so on a busy runway there is
// never a moment for a crossing. Every flight is decided separately and none reads
// another's state, so the turn is a short lease in the runway authority. It is not a
// hold on the runway: it only keeps the next departure from being given it. Arrivals
// never ask for it.

const (
	// turnAfter is how long the first in line has been refused before it has a turn.
	turnAfter = 5 * time.Minute
	// turnLasts is the longest a turn holds departures. One not used by then is over,
	// and the wait begins again. A departure lined up just before it began still goes
	// first, and nine in ten are airborne within two and a half minutes of that.
	turnLasts = 3 * time.Minute
	// turnEvery is how long after one turn began the next can begin on the same runway,
	// whoever's it is, so that departures go in between.
	turnEvery = 6 * time.Minute
	// turnLease outlives a few missed position reports, and little more: nobody is held
	// for an aircraft that has gone.
	turnLease = 15 * time.Second
	// wayAwaited is how long a turn holds departures with nothing left to wait for but the
	// way beyond. An aircraft rolling over it is past sooner. One standing on it is not, and
	// the departures would wait for nothing.
	wayAwaited = 90 * time.Second

	recordCrossingTurn = "crossing turn"
	recordTurnBegun    = "crossing turn begun"
)

// crossingWaiting is when the wait for a crossing began, or began again.
type crossingWaiting struct {
	Since time.Time `json:"since"`
}

// crossingTurn is a turn that began, and when it is over at the latest.
type crossingTurn struct {
	Until time.Time `json:"until"`
}

// waitForATurn counts how long a crossing has been refused, and takes, keeps or ends
// its turn.
func (m *Module) waitForATurn(ctx context.Context, rec *recorder, input contract.Input, surface contract.Surface, on pavement, crossing Crossing, refused refusal) {
	now, begun := input.Since(), !crossing.TurnUntil.IsZero()
	if crossing.RefusedAt.IsZero() || begun && !now.Before(crossing.TurnUntil) {
		m.forget(ctx, input, recordCrossingTurn, on.name)
		rec.Add(eventCrossingWaiting, crossingWaiting{Since: now})
		return
	}
	if now.Sub(crossing.RefusedAt) < turnAfter {
		return
	}
	if !m.onlyDeparturesInTheWay(ctx, surface, on, input, crossing, refused) && !(begun && awaitsTheWay(crossing, refused, now)) {
		m.forget(ctx, input, recordCrossingTurn, on.name)
		return
	}
	if begun {
		m.record(ctx, input, recordCrossingTurn, on.name, purposeCrossing, turnLease)
		return
	}
	if refused.reason == "occupied" && m.givenToAnArrival(ctx, input, on) {
		// A turn holds departures, and an arrival rolling out is not one. Where departures
		// use the runway too, the turn begins with the next of them.
		return
	}
	if _, first := m.record(ctx, input, recordTurnBegun, on.name, purposeCrossing, turnEvery); !first {
		return
	}
	m.record(ctx, input, recordCrossingTurn, on.name, purposeCrossing, turnLease)
	rec.Add(eventCrossingTurn, crossingTurn{Until: now.Add(turnLasts)})
}

// givenToAnArrival reports a runway held for an arrival. The authority says who has a
// runway only to a flight that asks for it, so one that is free is given straight back.
func (m *Module) givenToAnArrival(ctx context.Context, input contract.Input, on pavement) bool {
	standing, taken, _ := m.take(ctx, input, on, purposeCrossing, askingHold)
	if taken {
		_ = m.runways.Release(ctx, input.Station.Facility, on.name, input.Flight.ID)
		return false
	}
	return standing.Purpose == purposeArrival
}

// awaitsTheWay reports a crossing with its turn that lacks only the way beyond, which Ground
// was asked for a short while ago at most. Given up at once, the turn would end the moment
// the runway comes free.
func awaitsTheWay(crossing Crossing, refused refusal, now time.Time) bool {
	return refused.reason == reasonWayGivenBack &&
		(crossing.Way.WantedSince.IsZero() || now.Sub(crossing.Way.WantedSince) < wayAwaited)
}

// onlyDeparturesInTheWay reports a crossing refused for the use of the runway and
// nothing else, so that it could be given if no more departures were. crossingRefusal
// names only the first reason it comes to.
func (m *Module) onlyDeparturesInTheWay(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, crossing Crossing, refused refusal) bool {
	if refused.reason != "occupied" && refused.reason != "runway_held_for_"+purposeDeparture {
		return false
	}
	if _, _, inbound := arrivalBeforeAcross(surface, on, byNow(on, m.landingHere(ctx, surface, on, input)), crossing); inbound {
		return false
	}
	if _, unsure := m.notSeenLately(ctx, surface, on, input, purposeCrossing); unsure {
		return false
	}
	if _, queued := queuedToCross(surface, on, inThisLine(surface, on, input)); queued && !startedOff(crossing, input.World.Ownship) {
		return false
	}
	if _, first := m.firstAtTheSameLine(ctx, surface, on, input, crossing); first {
		return false
	}
	if _, standing := inTheWayBeyond(surface, on, input, crossing); standing {
		return false
	}
	_, coming := comingToTheFarLine(surface, on, input)
	return !coming
}

// holdForCrossing holds a departure short while a crossing has its turn. One already
// lined up or on the pavement goes first, and so does one in an emergency.
func (m *Module) holdForCrossing(ctx context.Context, rec *recorder, state State, input contract.Input, on pavement) (contract.Outcome, bool, error) {
	if state.Emergency != nil || state.Clearance != nil && samePavement(state.Clearance.Pavement, on.name) {
		return contract.Outcome{}, false, nil
	}
	if meters, measurable := metersFromRunway(on.runway, input.World.Ownship); measurable && meters <= onTheRunwayMeters {
		return contract.Outcome{}, false, nil
	}
	crossing, turn := m.recorded(ctx, input, recordCrossingTurn, on.name)
	if !turn {
		return contract.Outcome{}, false, nil
	}
	if state.HeldShort != nil && samePavement(state.HeldShort.Pavement, on.name) && input.Kind != contract.InputPilotTranscript {
		outcome, err := rec.Silent("tower_held_departure_crossing_has_its_turn")
		return outcome, true, err
	}
	rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "crossing_has_its_turn", HeldBy: crossing.FlightID})
	rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "crossing_has_its_turn"})
	outcome, err := rec.instruct(input, contract.CategoryInstruction,
		holdShortWords(input.Flight.Callsign, on.spoken, reasonTrafficCrossing), holdShort(on.spoken))
	return outcome, true, err
}
