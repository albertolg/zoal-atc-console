package ground

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Ground watching the surface rather than answering a radio call:
// runway and spacing alerts, holds that can be lifted, arrival at a runway or
// stand, and progressive taxi.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	// An ended flight session is a different journey, so its pavement and its
	// state both go. State left behind would describe the next flight wrongly,
	// such as HandedToTower dropping every acceptance Tower sends.
	//
	// This comes before the frequency gate because an ended session reaches
	// every position with no frequency at all.
	if input.WorldEvent != nil && input.WorldEvent.Kind == contract.WorldSessionEnded {
		// An ended session carries no station, so the airport is the one this
		// record is about. A release at a blank facility gives back nothing.
		at := input
		if at.Station.Facility == "" {
			at.Station.Facility = state.Facility
		}
		m.releaseRoute(ctx, at)
		// And the gate it was sent to, which would otherwise stay held for
		// standHoldLife and turn other arrivals away.
		if state.Stand != "" && m.stands != nil {
			_ = m.stands.Release(ctx, at.Station.Facility, state.Stand, input.Flight.ID)
		}
		rec := &recorder{}
		rec.Add(eventFlightSessionEnded, flightSessionEnded{})
		return rec.Silent("ground_flight_session_ended")
	}
	// Off-frequency aircraft still remain in input.World.Tracks. This gate only
	// prevents Ground from addressing the flight; it never filters surveillance.
	if !input.OnFrequency() {
		rec := &recorder{}
		if m.reachedTower(ctx, state, input) {
			rec.Add(eventHandoffDone, handoffDone{})
		}
		// Its gate stays its own while Tower has it. One lost meanwhile is put right
		// when it is back on this frequency.
		m.renewStand(ctx, rec, state, input)
		if outcome, decided, err := m.watchPavementAway(ctx, rec, state, input); decided || err != nil {
			return outcome, err
		}
		if len(rec.Events) > 0 {
			return rec.Silent("ground_pilot_on_tower_frequency")
		}
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_ground_frequency"}, nil
	}
	if outcome, decided, err := m.repeatHandoff(ctx, state, input); decided || err != nil {
		return outcome, err
	}
	if state.Taxi == nil {
		if state.Pushback != nil && !state.Pushback.Approved {
			return m.resumeHeldPushback(ctx, state, input)
		}
		if state.heldForTraffic() && !state.HandedToTower {
			m.renewPushback(ctx, state, input)
			return m.resumeHeldTaxi(ctx, state, input)
		}
		m.renewPushback(ctx, state, input)
		return contract.Outcome{NoActionReason: "ground_has_no_instruction_in_force"}, nil
	}
	field, issue := m.field(ctx, input)
	rec := &recorder{}
	if field == nil {
		rec.Add(eventSurfaceUnavailable, surfaceUnavailable{Airport: input.Station.Facility, Reason: issue})
		return rec.Silent("ground_surface_unavailable")
	}
	instruction := *state.Taxi

	// Released by observed progress, not on a timer, because Ground cannot know
	// how long a taxi takes.
	m.releasePassed(ctx, input, field, instruction.Path)
	m.begins(ctx, rec, state, input)
	if state.RampHeld == "" || !state.ClearSince.IsZero() {
		m.renewRoute(ctx, rec, input, field, instruction)
	} else if m.zones != nil && input.Since().Sub(instruction.Reserved) >= routeRenewal {
		// An arrival giving way may have given its pavement ahead back on purpose.
		// It keeps what it still holds and takes nothing more until the way is clear.
		m.renewHeld(ctx, rec, input)
	}
	// Ahead of everything below that ends the turn, so that no wait on the way costs it
	// its gate.
	gateLost := m.renewStand(ctx, rec, state, input)

	if outcome, decided, err := m.watchHoldShort(ctx, rec, field, state, instruction, input); decided || err != nil {
		return outcome, err
	}
	// Before anything else that could end the turn: an aircraft off its route
	// with a runway in front of it is urgent.
	state.RouteWatch = noteRoute(rec, field, state, input)
	if outcome, decided, err := watchWrongRunway(rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if state.Merge != nil && !state.HandedToTower && state.AwayAtTower == "" && state.OfferedToTower == "" {
		return m.watchMerge(ctx, rec, field, state, input)
	}
	// Before it is held for the aircraft ahead, which may be the one on its gate.
	if outcome, decided, err := m.watchGate(ctx, rec, field, state, input, gateLost); decided || err != nil {
		return outcome, err
	}
	// Two bound for one junction from different sides are put in order before either is
	// stopped for what is ahead of it.
	order := m.orderAtJoins(ctx, field, state, input)
	ahead := order.withoutThem(input)
	if outcome, decided, err := m.watchRamp(ctx, rec, field, state, ahead); decided || err != nil {
		return outcome, err
	}
	push := m.pushAhead(ctx, field, state, input)
	if push == nil || push.out {
		// One still to be pushed is not on the route, so no other way goes round it.
		if outcome, decided, err := m.breakHeadOn(ctx, rec, field, state, ahead, order); decided || err != nil {
			return outcome, err
		}
	}
	noteLocked(rec, state, input, order)
	if outcome, decided, err := repeatSendFirst(rec, field, state, input, order); decided || err != nil {
		return outcome, err
	}
	if order.waitFor != nil {
		if outcome, decided, err := stopForJoin(rec, state, input, order); decided || err != nil {
			return outcome, err
		}
	}
	if order.waitFor == nil || state.SpacingHeld == "" {
		if outcome, decided, err := keepSpacing(rec, field, state, ahead, push); decided || err != nil {
			return order.pastHolding(state, outcome), err
		}
	}
	// Before the aircraft is handed over at the runway it was sent to, because
	// the field may now be departing another one.
	if outcome, decided, err := m.watchRunwayChange(ctx, rec, state, input); decided || err != nil {
		return outcome, err
	}
	// Reaching the runway ends Ground's job, and the console can see it, so the
	// handoff does not wait for the pilot to report it.
	if outcome, decided, err := m.watchArrival(ctx, rec, state, field, instruction, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.watchParked(ctx, rec, field, state, instruction, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.watchRoute(ctx, rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.watchStopped(ctx, rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if !state.Progressive {
		return rec.Silent("ground_world_observed")
	}
	step, words, ok := nextStep(field, instruction, input)
	if !ok || step <= state.ProgressiveStep {
		// Either the aircraft is not at a place on its route, or it has not
		// moved on since the last step. The same step is not repeated.
		return rec.Silent("ground_progressive_step_unchanged")
	}
	rec.Add(eventProgressiveAdvanced, progressiveAdvanced{Step: step})
	return rec.speak(input, contract.CategoryInstruction, words)
}

// watchPavementAway gives back the pavement of an aircraft that is on Tower's
// channel. It holds its route until Ground sees it past, and it is still
// taxiing: across a runway, or up to one. Kept until it lapsed, the route of a
// departure long gone held a pushback for nine minutes.
func (m *Module) watchPavementAway(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Taxi == nil || m.zones == nil || input.Station.Facility != state.Facility ||
		!state.HandedToTower && state.AwayAtTower == "" {
		return contract.Outcome{}, false, nil
	}
	if input.World.Ownship.OnGround {
		if field, _ := m.field(ctx, input); field != nil {
			m.releasePassed(ctx, input, field, state.Taxi.Path)
			// One waiting to cross still has the way on to itself, however long
			// Tower keeps it.
			before := len(rec.Events)
			if state.AwayAtTower != "" {
				m.renewRoute(ctx, rec, input, field, *state.Taxi)
			}
			if len(rec.Events) > before {
				outcome, err := rec.Silent("ground_route_renewed_while_away")
				return outcome, true, err
			}
		}
		return contract.Outcome{}, false, nil
	}
	if !state.Taxi.DestinationRunway || !state.HandedToTower {
		return contract.Outcome{}, false, nil
	}
	m.releaseRoute(ctx, input)
	rec.Add(eventTaxiCompleted, taxiCompleted{ID: state.Taxi.ID, Destination: state.Taxi.Destination})
	outcome, err := rec.Silent("ground_departure_airborne")
	return outcome, true, err
}

// watchArrival hands the aircraft to Tower when it has reached the runway it
// was taxied to, without waiting to be told. The aircraft must be stopped as
// well as arrived, so the pilot is not given a handoff while still taxiing to
// the line.
func (m *Module) watchArrival(ctx context.Context, rec *recorder, state State, field *diagram, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" {
		// Gone, away being crossed, or already offered.
		return contract.Outcome{}, false, nil
	}
	if state.RouteWatch.stopOutstanding() {
		// Stopped by the guard at a runway it was not sent to this way, where
		// Tower does not expect it. It needs a new route first.
		return contract.Outcome{}, false, nil
	}
	// A taxi across a runway can end at two: the hold short in the way, and the
	// destination. Both are watched, because an aircraft that crosses without
	// Tower leaves its hold short in force behind it and still has to be handed
	// over at its departure runway. holdShortReport answers the same two.
	ownshipPosition := input.World.Ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	// A hold line off the route counts only for an aircraft that has left the
	// route, which is a pilot who took another way to the runway. An aircraft
	// on its route may stop near a hold line on another taxiway without having
	// arrived, and one Ground stopped for traffic has not arrived anywhere.
	offRoute := field.metersFromRoute(instruction.Path, input.World.Ownship) > offRouteMeters &&
		state.SpacingHeld == ""
	onPath := make(map[string]bool, len(instruction.Path))
	for i, id := range instruction.Path {
		// Where a route begins is not where it arrives, unless it goes over the
		// runway from there: a route that turns back from a hold line, or leads
		// away from the one an arrival came off over, has that line on it.
		// One it has been over is behind it, though the route may come back to
		// that runway.
		if i < instruction.passedLines() {
			continue
		}
		if i > 0 || len(instruction.Path) == 1 || field.crossesFromStart(instruction.Path) {
			onPath[id] = true
		}
	}
	own := field.crossesItsOwn(instruction)
	for _, arrival := range arrivalsFor(field, instruction) {
		// Any holding position protecting the runway counts, not only the one
		// the route planned through, because a field may have several ways onto
		// one runway and the pilot may stop at another.
		runway, charted := field.surface.FindRunway(arrival.runway)
		if !charted {
			continue
		}
		nearest := math.MaxFloat64
		for _, hold := range field.holdsFor(runway, arrival.runway) {
			if own && sameRunway(arrival.runway, instruction.Destination) && hold.ID != ownLine(instruction, arrival.purpose) {
				continue
			}
			if !offRoute && (!onPath[hold.ID] ||
				arrival.purpose == handoffForDeparture && goesPast(field, instruction, runway, hold, input.World.Ownship)) {
				continue
			}
			meters := ownshipPosition.SurfaceMeters(hold.Position())
			if meters < nearest {
				nearest = meters
			}
		}
		if nearest > arrivedMeters || input.World.Ownship.GroundspeedKts >= arrivedBelowKts {
			continue
		}
		if arrival.purpose == handoffForCrossing {
			outcome, err := m.offerCrossing(ctx, rec, state, field, instruction, arrival.runway, input)
			return outcome, true, err
		}
		// Stopped at the runway it is departing is not yet asking for takeoff.
		outcome, err := m.handOffToTower(ctx, rec, input, arrival.runway,
			arrival.purpose, beyondTheRunway(field, instruction, arrival.runway, arrival.purpose),
			false, nil, cancelReadbackTimer(instruction.ID))
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// offerCrossing offers Tower an aircraft stopped at a runway it has to cross, which is
// asking for the crossing.
func (m *Module) offerCrossing(ctx context.Context, rec *recorder, state State, field *diagram, instruction TaxiInstruction, runway string, input contract.Input) (contract.Outcome, error) {
	if instruction.owesHoldShorts() {
		return m.askForHoldShorts(rec, state, input)
	}
	reservedTo, clear, refused := m.askOnward(ctx, input, field, instruction, runway)
	if !clear {
		noteRefused(rec, state, refusedBy(input, refused))
		// It waits at the line, and is offered once there is a way on.
		return rec.Silent("ground_crossing_waits_for_the_way_on")
	}
	return m.handOffToTower(ctx, rec, input, runway, handoffForCrossing,
		beyondTheRunway(field, instruction, runway, handoffForCrossing),
		true, reservedTo, cancelReadbackTimer(instruction.ID))
}

// askForHoldShorts is an aircraft at the first of several runways that has not
// read back what it was told. It is not offered to Tower: once across, it could
// be at the next line before anything more can be said to it. The readback timer
// asks a few times only, so one still waiting here is asked again now and then.
func (m *Module) askForHoldShorts(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	instruction := *state.Taxi
	if state.reminderInLine(input.Since()) {
		return rec.Silent("ground_reminder_waiting_for_the_channel")
	}
	if input.Since().Sub(instruction.AskedAt) < holdAskAfter || input.PilotIsAnswering(instruction.IssuedAtTurn) &&
		input.Since().Sub(instruction.AskedAt) < 2*holdAskAfter {
		return rec.Silent("ground_crossing_waits_for_the_hold_shorts_to_be_read_back")
	}
	return m.askAgain(rec, state, input)
}

// watchParked ends a taxi to a stand, or anywhere that is not a runway, once
// the aircraft is stopped where it was sent (docs/architecture/exploration.md).
// Ground offers a new taxi only when none is in force, so without this a parked
// aircraft could not ask for another.
func (m *Module) watchParked(ctx context.Context, rec *recorder, field *diagram, state State, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	ownshipPosition := input.World.Ownship.Position()
	if instruction.DestinationRunway || instruction.DestinationNode == "" || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	node, known := field.nodes[instruction.DestinationNode]
	if !known {
		return contract.Outcome{}, false, nil
	}
	// A stand is reached within atStandMeters, not the hold-line allowance:
	// stands sit a wingspan apart, so the wider limit would count an aircraft
	// as parked before it reached the apron.
	reach := float64(arrivedMeters)
	if node.Kind == contract.SurfaceParking {
		reach = atStandMeters
		if state.SpacingHeld != "" {
			// Held short of it, it has not arrived. Without its taxi nobody would send it on.
			// Its nose gear is what arrives: it faces the stand it is held short of.
			reach = onStandMeters
			ahead := field.noseGearMeters(input.World.Ownship.AircraftType)
			ownshipPosition = ownshipPosition.Destination(input.World.Ownship.HeadingDeg, ahead/1852)
		}
	}
	if ownshipPosition.SurfaceMeters(node.Position()) > reach ||
		input.World.Ownship.GroundspeedKts >= arrivedBelowKts {
		return contract.Outcome{}, false, nil
	}
	m.releaseRoute(ctx, input)
	rec.Add(eventTaxiCompleted, taxiCompleted{ID: instruction.ID, Destination: instruction.Destination})
	outcome, err := rec.Silent("ground_taxi_completed", cancelReadbackTimer(instruction.ID))
	return outcome, true, err
}

// arrival is a runway this taxi can end at, and why reaching it gives the
// aircraft to Tower.
type arrival struct {
	runway  string
	purpose string
}

// ownLine is the one line that counts for a taxi over the runway it departs from: where
// it crosses, or where it ends.
func ownLine(instruction TaxiInstruction, purpose string) string {
	if purpose == handoffForCrossing {
		return instruction.HoldLine
	}
	return instruction.DestinationNode
}

// arrivalsFor is the hold short in the way and the runway at the end, in that
// order, so an aircraft stopped at the nearer one is answered about it. On a
// taxi straight to a departure runway they are the same runway and give one
// entry. A taxi that goes over that runway first has both: it is crossed at one
// line, and departed from at another. A stand is no runway, whatever its number: an arrival
// bound for stand F12 is only crossed over runway 12.
func arrivalsFor(field *diagram, instruction TaxiInstruction) []arrival {
	var out []arrival
	departs := instruction.DestinationRunway && !instruction.atItsOwnCrossing(field) &&
		sameRunway(instruction.Destination, instruction.HoldShort)
	if instruction.HoldShort != "" {
		purpose := handoffForCrossing
		if departs {
			purpose = handoffForDeparture
		}
		out = append(out, arrival{instruction.HoldShort, purpose})
	}
	if instruction.DestinationRunway && !departs {
		// Reaching the runway they were taxied to is a departure whatever
		// happened at the hold short.
		out = append(out, arrival{instruction.Destination, handoffForDeparture})
	}
	return out
}

// watchHoldShort alerts an aircraft that is not honouring its hold short. It
// cannot wait for the pilot to call.
//
// The aircraft is stopped, so the alert is a hold somebody has to end. Tower does
// where the aircraft is offered to it from there (watchArrival), and Ground where the
// aircraft was not at the line yet (watchStopped).
func (m *Module) watchHoldShort(ctx context.Context, rec *recorder, field *diagram, state State, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	if instruction.HoldShort == "" {
		if state.AlertedRunway != "" {
			rec.Add(eventIncursionCleared, incursionCleared{Runway: state.AlertedRunway})
		}
		return contract.Outcome{}, false, nil
	}
	runway, known := field.surface.FindRunway(instruction.HoldShort)
	if !known {
		return contract.Outcome{}, false, nil
	}
	meters, measurable := metersFromRunway(runway, input.World.Ownship)
	if !measurable {
		return contract.Outcome{}, false, nil
	}
	switch {
	case meters <= incursionMeters && !sameRunway(state.AlertedRunway, instruction.HoldShort) &&
		!comingOff(field, instruction, runway, input.World.Ownship) && !waitsForItsTaxi(state, instruction, input):
		words := holdPositionWords(input.Flight.Callsign, instruction.HoldShort)
		if (state.HandedToTower || state.AwayAtTower != "") && m.offeredTower(ctx, state, input) == input.Station.FrequencyHz {
			// Tower may have cleared it onto the runway on this same channel. This
			// position cannot tell, and must not stop it there.
			rec.Add(eventIncursionObserved, incursionObserved{Runway: instruction.HoldShort})
			outcome, err := rec.speak(input, contract.CategorySafetyAlert, words)
			return outcome, true, err
		}
		watch := noteRoute(rec, field, state, input)
		watch.HeldSince = input.Since()
		rec.Add(eventRouteWatched, routeWatched{Watch: watch})
		rec.Add(eventIncursionObserved, incursionObserved{Runway: instruction.HoldShort, ID: input.TransmissionID()})
		outcome, err := rec.instruct(input, contract.CategorySafetyAlert, words,
			[]contract.Element{contract.Actionless(contract.ElementHoldPosition)})
		return outcome, true, err
	case meters > incursionClearMeters && state.AlertedRunway != "":
		// Clear again, so the alert is rearmed. The gap between the two
		// distances keeps an aircraft on the hold line from flipping between
		// alerted and clear.
		rec.Add(eventIncursionCleared, incursionCleared{Runway: state.AlertedRunway})
	}
	return contract.Outcome{}, false, nil
}

// waitsForItsTaxi reports an aircraft standing with a taxi it has not heard yet. It is
// not going anywhere, and an alert would go out ahead of the taxi and overrule it.
func waitsForItsTaxi(state State, instruction TaxiInstruction, input contract.Input) bool {
	return !instruction.Heard && !state.HandedToTower && input.World.Ownship.GroundspeedKts <= spacingMovingKts
}

// nextStep is the one thing to do next, worked out from where the aircraft is
// rather than from the last step given.
func nextStep(field *diagram, instruction TaxiInstruction, input contract.Input) (int, contract.Words, bool) {
	node, meters, found := field.nearest(input.World.Ownship)
	if !found || meters > locatedMeters {
		return 0, nil, false
	}
	index := indexOf(instruction.Path, node.ID)
	if index < 0 || index >= len(instruction.Path)-1 {
		return 0, nil, false
	}
	callsign := input.Flight.Callsign
	current, known := field.taxiwayBetween(instruction.Path[index], instruction.Path[index+1])
	if !known {
		return 0, nil, false
	}
	destination := place{Label: instruction.Destination, Runway: instruction.DestinationRunway}
	if index+2 > len(instruction.Path)-1 {
		return index, progressiveArrivalWords(callsign, current, destination), true
	}
	next, _ := field.taxiwayBetween(instruction.Path[index+1], instruction.Path[index+2])
	if next == current {
		next = ""
	}
	return index, progressiveWords(callsign, current, next), true
}

func indexOf(path []string, id string) int {
	for i, candidate := range path {
		if candidate == id {
			return i
		}
	}
	return -1
}

// handleTimer is Ground acting on a deadline that has passed.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerAnswerDue:
		// Not a deadline about the pilot: Ground's own note that it owes an
		// answer, due immediately.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.Taxi == nil || state.Taxi.ReadBack {
			return rec.Silent("ground_readback_already_complete")
		}
		// The pilot has transmitted since this deadline was set, and it is
		// still being transcribed or judged. Restart the clock rather than
		// remind somebody who may be answering.
		if input.PilotIsAnswering(max(input.Timer.ArmedAtTurn, state.PassedTurn)) {
			return rec.Silent("ground_pilot_is_already_answering",
				readbackTimer(state.Taxi.ID, input.Since(), state.Taxi.Words()))
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Taxi.ID) {
			return rec.Silent("ground_stale_readback_timer")
		}
		// The cockpit has not reported the words played, and nobody can be late
		// reading back what they have not heard. The delivery result restarts
		// the clock with the full window or withdraws the instruction; this
		// finds out what became of the call if that result is lost.
		if !state.Taxi.Heard {
			return m.resultMissing(ctx, rec, state, input)
		}
		if !input.OnFrequency() {
			// The aircraft is not listening on this frequency.
			return rec.Silent("aircraft_not_addressable_on_ground_frequency")
		}
		if state.HandedToTower || state.AwayAtTower != "" {
			// Tower's aircraft now, so its taxi readback is not chased.
			return rec.Silent("ground_handed_to_tower")
		}
		if state.SpacingHeld != "" || state.RampHeld != "" {
			// Told to hold since: "verify, continue taxi" would send it on. It is
			// asked once it has been told to continue (G189).
			return rec.Silent("ground_held_before_its_readback",
				readbackTimer(state.Taxi.ID, input.Since(), state.Taxi.Words()))
		}
		if state.reminderInLine(input.Since()) {
			return rec.Silent("ground_reminder_waiting_for_the_channel",
				readbackTimer(state.Taxi.ID, input.Since(), state.Taxi.Words()))
		}
		if state.Taxi.Reminders >= maxReadbackReminders && !state.reminderOwed() {
			// Reminders are bounded. The hold short stands whether or not it
			// was read back.
			return rec.Silent("ground_readback_unacknowledged")
		}
		return m.askAgain(rec, state, input)

	case timerHandoffOverdue:
		if state.HandedToTower || state.OfferedToTower == "" {
			return rec.Silent("ground_handoff_not_outstanding")
		}
		if input.Timer.ID != handoffTimerID(state.OfferedToTower) {
			return rec.Silent("ground_stale_handoff_timer")
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_ground_frequency")
		}
		// Tower did not answer. This console may not even host one, and the
		// aircraft cannot be left at the hold short, so it is sent.
		return m.sendToTower(ctx, rec, state, input, state.OfferedToTower)

	default:
		return rec.Silent("ground_timer_not_recognised")
	}
}

// Taxiing aircraft one behind the other.
//
// A taxi instruction behind traffic says "follow" when it is issued, which does
// not cover a queue that forms afterwards. So Ground watches the space ahead of
// an aircraft it is taxiing. Moving, with another aircraft close ahead along
// its heading, it is stopped with "hold position, traffic ahead", and it is
// told to continue when the gap has opened again. Pilots keep their own spacing
// in a queue; this steps in when they are about to run out of it.
const (
	// spacingHoldMeters is how close ahead another aircraft can be, measured
	// between reference points, before a taxiing aircraft is stopped: two
	// widebody lengths, which leaves one of clear pavement.
	spacingHoldMeters = 120
	// spacingResumeMeters is the gap that lets it continue, wider than the hold
	// so an aircraft creeping along behind a slow one is not stopped and
	// started on every position report.
	spacingResumeMeters = 250
	// spacingAheadDeg is how far either side of the aircraft's heading counts
	// as ahead of it.
	spacingAheadDeg = 45
	// spacingMovingKts is taxiing rather than standing.
	spacingMovingKts = 3
)

// watchSpacing stops an aircraft about to run into the one in front of it, and
// lets it go again when there is room.
func watchSpacing(rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedToTower || state.AwayAtTower != "" || state.RampHeld != "" {
		// A hold short of the stand is watchRamp's, and ends when the departure
		// has gone rather than when there is room. An aircraft handed to Tower,
		// or lent to it to cross, is Tower's to move, even if it was handed
		// over still held here.
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	ahead, meters, found := trafficAhead(field, state, input)
	if state.SpacingHeld != "" {
		if !found || meters >= spacingResumeMeters {
			if !longClear(rec, state, input) || holdWaiting(state, input) {
				return contract.Outcome{}, false, nil
			}
			outcome, err := sayContinue(rec, state, input, meters)
			return outcome, true, err
		}
		// Traffic again needs no words where the hold is still on its way: that
		// stops the aircraft for this as well.
		notClear(rec, state, input, ahead, meters, false)
		if !holdUnheard(state, input) {
			return contract.Outcome{}, false, nil
		}
		// Perhaps never told to hold, and so stopped now if it is still closing.
	}
	if ownship.GroundspeedKts <= spacingMovingKts || !found || meters >= spacingHoldMeters {
		return contract.Outcome{}, false, nil
	}
	if state.Taxi != nil && inRunwayQueue(field, *state.Taxi, ownship) {
		return contract.Outcome{}, false, nil
	}
	outcome, err := sayHold(rec, input, ahead, meters, false)
	return whileItFits(outcome, state, input, ahead, meters), true, err
}

// trafficAhead is the nearest aircraft on the ground ahead of this one along
// its heading, and how far. A target whose reports have stopped does not count,
// except for a while toward a hold already given (reportsCount), and with a
// cleared route only a target on it does. Otherwise an aircraft would be held
// behind one that has gone, is parked beside the lane, or is waiting on this one.
func trafficAhead(field *diagram, state State, input contract.Input) (contract.Track, float64, bool) {
	ownship := input.World.Ownship
	var route []string
	if field != nil && state.Taxi != nil && len(state.Taxi.Path) >= 2 {
		route = state.Taxi.Path
	}
	var nearest contract.Track
	best, found := 0.0, false
	for _, track := range input.World.Tracks {
		if !track.OnGround || track.FlightID == input.Flight.ID {
			continue
		}
		if !currentEnough(track, input, reportsCount(state.SpacingHeld != "")) {
			continue
		}
		if field != nil && route != nil {
			if _, _, on := placeOnRoute(field, track, route); !on || onOtherStand(field, track, route) {
				continue
			}
		}
		position := contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg}
		at := position.Position()
		if !at.Usable() {
			continue
		}
		ownshipPosition := ownship.Position()
		meters := ownshipPosition.SurfaceMeters(track.Position())
		if meters > spacingResumeMeters*2 {
			continue
		}
		east, north := ownshipPosition.OffsetMeters(track.Position())
		bearing := math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
		off := math.Abs(math.Mod(bearing-ownship.HeadingDeg+540, 360) - 180)
		if off > spacingAheadDeg {
			continue
		}
		if !found || meters < best {
			nearest, best, found = track, meters, true
		}
	}
	return nearest, best, found
}

// resumeHeldTaxi is the taxi a hold for traffic was keeping back, issued
// unasked once the traffic is out of the way. The pilot's request is still open
// (taxiHeldForTraffic keeps it), so the route is planned again from it each
// time the world changes. While it is still blocked nothing is said, because
// the pilot has already been told to hold.
func (m *Module) resumeHeldTaxi(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if state.openTaxiConversation(input.Since()) == nil {
		return contract.Outcome{NoActionReason: "ground_held_request_expired"}, nil
	}
	if !input.World.Ownship.OnGround {
		return contract.Outcome{NoActionReason: "ground_held_aircraft_airborne"}, nil
	}
	if state.Unheard != nil && input.World.Ownship.GroundspeedKts > spacingMovingKts {
		// An alert overruled its taxi, and it has not stopped yet.
		return contract.Outcome{NoActionReason: "ground_waits_for_the_aircraft_to_stop"}, nil
	}
	attempt := &recorder{trial: true}
	judged := judgement{Intent: intentTaxiRequest, Confidence: 1}
	var reason contract.Words
	if now, changed := m.followsTheChange(ctx, state, input); changed {
		request := *state.openTaxiConversation(input.Since())
		request.Destination, request.InUse = "runway "+now, now
		state.TaxiConversation, reason = &request, runwayChangeWords()
	}
	outcome, err := m.taxiWith(ctx, attempt, state, input, judged, reason)
	if err != nil {
		return contract.Outcome{}, err
	}
	var waitsFor []string
	for _, event := range outcome.Events {
		switch event.Kind {
		case eventTaxiIssued:
			return outcome, nil
		case eventTaxiHeldForTraffic:
			held, err := contract.DecodeEvent[taxiHeldForTraffic](contract.RoleGround, event)
			if err != nil {
				return contract.Outcome{}, err
			}
			waitsFor = held.waitsFor()
		}
	}
	if rerouted, decided, err := m.rerouteHeld(ctx, state, input); decided || err != nil {
		return rerouted, err
	}
	rec := &recorder{}
	noteRefused(rec, state, waitsFor)
	return rec.Silent("ground_still_held_for_traffic")
}

// followsTheChange is the runway now in use, for an aircraft held since it asked for
// the one that was in use then. Another runway than that was the pilot's own choice, and
// stands, as it does for a taxi under way (watchRunwayChange).
func (m *Module) followsTheChange(ctx context.Context, state State, input contract.Input) (string, bool) {
	request := state.openTaxiConversation(input.Since())
	if request == nil || request.InUse == "" || !sameRunway(normalizeRunwaySlot(request.Destination), request.InUse) {
		return "", false
	}
	now := m.inUse(ctx, input)
	return now, now != "" && !sameRunway(now, request.InUse)
}

// atRunwayMeters is how close to the holding point a taxi ends at counts as
// being in the queue for that runway.
const atRunwayMeters = 300.0

// nearDestination reports an aircraft within reach of the holding point its
// taxi ends at.
func nearDestination(field *diagram, instruction TaxiInstruction, ownship contract.AircraftState) bool {
	if field == nil {
		return false
	}
	node, found := field.nodes[instruction.DestinationNode]
	if !found {
		return false
	}
	ownshipPosition := ownship.Position()
	return ownshipPosition.SurfaceMeters(node.Position()) <= atRunwayMeters
}

// inRunwayQueue reports a departure within reach of its runway. The queue there is
// Tower's: a pilot behind another at the holding point is about to be told to
// contact Tower, and moves up as the queue does. A "hold position" from Ground
// would keep them where they are after Tower has them.
func inRunwayQueue(field *diagram, instruction TaxiInstruction, ownship contract.AircraftState) bool {
	return instruction.DestinationRunway && nearDestination(field, instruction, ownship)
}

// goesPast reports a hold line for the departure runway that the route only goes
// by on its way to the line it ends at. An aircraft stopped there has not arrived.
// Within reach of the end any line counts. So does one the route goes on from to
// the runway or its other side, even round the end of it: the aircraft holds short
// there.
func goesPast(field *diagram, instruction TaxiInstruction, runway contract.Runway, hold contract.SurfaceNode, ownship contract.AircraftState) bool {
	if _, charted := field.nodes[instruction.DestinationNode]; !charted ||
		hold.ID == instruction.DestinationNode || nearDestination(field, instruction, ownship) {
		return false
	}
	at := slices.Index(instruction.Path, hold.ID)
	return at >= 0 && !field.entersFrom(instruction.Path, at, runway) &&
		field.staysBeside(instruction.Path[at:], runway)
}

// changeWaitsFor is how long a taxi waits for its new route after a runway change
// before it goes on to the runway it was sent to.
const changeWaitsFor = 2 * time.Minute

// watchRunwayChange sends a departure taxiing to the runway in use to the new
// one when the field changes runways. The taxi is issued again from where the
// aircraft is, with "runway change" before it, and needs its readback like any
// other.
//
// Only a taxi sent to the runway in use is moved: a different runway the pilot
// asked for stands, and so does the runway of one already in line for it
// (keepsRunway). An aircraft already offered or given to Tower is Tower's.
// Where the new route is held by traffic or cannot be routed, nothing is said:
// the aircraft keeps its instruction and Ground tries again on the next report.
// After changeWaitsFor it goes on with the taxi it has as well, and is given to
// Tower at the old runway if it gets there first. At the head of a line it has no
// way back, because the aircraft behind it hold the only taxiway.
func (m *Module) watchRunwayChange(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	instruction := state.Taxi
	if instruction == nil || !instruction.DestinationRunway || instruction.Inbound || instruction.Unspoken {
		return contract.Outcome{}, false, nil
	}
	if state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" || state.Emergency {
		return contract.Outcome{}, false, nil
	}
	if instruction.FieldRunway == "" || !sameRunway(instruction.Flow, instruction.FieldRunway) {
		return contract.Outcome{}, false, nil
	}
	now := m.inUse(ctx, input)
	if now == "" || sameRunway(now, instruction.FieldRunway) {
		return contract.Outcome{}, false, nil
	}
	if m.keepsRunway(ctx, rec, state, input, now) {
		return contract.Outcome{}, false, nil
	}
	judged := judgement{Intent: intentTaxiRequest, Confidence: 1,
		Slots: contract.Slots{"destination": "runway " + now}}
	trial := &recorder{trial: true}
	outcome, err := m.taxiWith(ctx, trial, state, input, judged, runwayChangeWords())
	if err != nil {
		return contract.Outcome{}, true, err
	}
	if !issues(outcome) {
		waits := instruction.ChangeWaits
		if !sameRunway(waits.Runway, now) {
			rec.Add(eventRunwayChangeWaits, runwayChangeWaits{Runway: now, Since: input.Since()})
		} else if input.Since().Sub(waits.Since) >= changeWaitsFor {
			return contract.Outcome{}, false, nil
		}
		outcome, err := rec.Silent("ground_runway_change_waiting")
		return outcome, true, err
	}
	outcome.Events = append(append([]contract.DomainEvent{}, rec.Events...), outcome.Events...)
	return outcome, true, nil
}

// issues is whether an outcome gives a new taxi instruction.
func issues(outcome contract.Outcome) bool {
	_, issued := issuedIn(outcome)
	return issued
}
