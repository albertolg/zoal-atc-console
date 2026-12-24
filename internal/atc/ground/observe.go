package ground

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Ground watching the surface rather than answering a radio call.
//
// One thing here can be urgent: an aircraft moving onto a runway it was told to
// hold short of. Everything else is help for a pilot who asked for it.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	// A flight session that ended is a different journey, and nothing Ground
	// knew about the last one is true of this one. The pavement it was holding
	// goes back and its own state goes with it.
	//
	// Keeping the state was G26, deferred to M-G7 as a tidiness matter. It is
	// not one. A handoff completed at the end of one flight left HandedToTower
	// set, and on the next flight in the same airframe every acceptance Tower
	// sent was dropped as "the aircraft has already gone": the pilot reported
	// holding short of 25 twice, Tower agreed to take them both times, and
	// nobody ever said "contact Tower". Ground had handed this aeroplane over
	// seventeen hours earlier.
	//
	// Before the frequency gate: an ended session reaches every position
	// addressed to no frequency at all, and behind the gate Ground forgot
	// nothing and gave no pavement back (#1079).
	if input.WorldEvent != nil && input.WorldEvent.Kind == contract.WorldSessionEnded {
		// An ended session reaches every position with no station, so the
		// airport is the one this record says it is about. Released at the
		// input's own, which is blank, it gave back nothing: the pavement of
		// every AI aircraft that left was held until it lapsed (#1079).
		at := input
		if at.Station.Facility == "" {
			at.Station.Facility = state.Facility
		}
		m.releaseRoute(ctx, at)
		// And the gate it was sent to. An arrival cleared to taxi to gate 12
		// that left before parking, or parked and left two minutes later as
		// an AI arrival does, kept the gate for the hold's thirty minutes,
		// and every arrival behind it was sent elsewhere or refused.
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
		return contract.Outcome{NoActionReason: "aircraft_not_addressable_on_ground_frequency"}, nil
	}
	if state.Taxi == nil {
		if state.Pushback != nil && !state.Pushback.Approved {
			return m.resumeHeldPushback(ctx, state, input)
		}
		if state.heldForTraffic() && !state.HandedToTower {
			return m.resumeHeldTaxi(ctx, state, input)
		}
		return contract.Outcome{NoActionReason: "ground_has_no_instruction_in_force"}, nil
	}
	field, issue := m.field(ctx, input)
	rec := &recorder{}
	if field == nil {
		rec.Add(eventSurfaceUnavailable, surfaceUnavailable{Airport: input.Station.Facility, Reason: issue})
		return rec.Silent("ground_surface_unavailable")
	}
	instruction := *state.Taxi

	// Pavement goes back as the aircraft is seen past it rather than on a
	// timer, because Ground cannot know how long a taxi takes and a taxiway
	// handed on a clock would go to somebody else under a moving aeroplane.
	m.releasePassed(ctx, input, field, instruction.Path)
	if state.RampHeld == "" {
		// An arrival giving way has given its pavement ahead back on purpose.
		m.renewRoute(ctx, rec, input, field, instruction)
	}

	if outcome, decided, err := watchHoldShort(rec, field, state, instruction, input); decided || err != nil {
		return outcome, err
	}
	// Before anything else that could end the turn: an aircraft off its route
	// with a runway in front of it is the other thing here that is urgent.
	state.RouteWatch = noteRoute(rec, field, state, input)
	if outcome, decided, err := watchWrongRunway(rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.watchRamp(ctx, rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.breakHeadOn(ctx, rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := watchSpacing(rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	// Before the aircraft is handed over at the runway it was sent to: a
	// field that has turned round is departing somewhere else.
	if outcome, decided, err := m.watchRunwayChange(ctx, rec, state, input); decided || err != nil {
		return outcome, err
	}
	// Arriving at the runway Ground sent them to is the end of Ground's job,
	// and it is something the console can see. Waiting for the pilot to
	// announce it leaves an aircraft sitting at the hold line on a frequency
	// that has nothing left to say to it, which is where this was found: the
	// pilot had to call Ground to be sent to Tower.
	if outcome, decided, err := m.watchArrival(ctx, rec, state, field, instruction, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.watchParked(ctx, rec, field, instruction, input); decided || err != nil {
		return outcome, err
	}
	if outcome, decided, err := m.watchRoute(ctx, rec, field, state, input); decided || err != nil {
		return outcome, err
	}
	if !state.Progressive {
		return rec.Silent("ground_world_observed")
	}
	step, words, ok := nextStep(field, instruction, input)
	if !ok || step <= state.ProgressiveStep {
		// Either the aircraft is not somewhere on its route that this console
		// recognises, or it has not moved on since the last step. Repeating an
		// instruction the pilot is already following is not progressive taxi.
		return rec.Silent("ground_progressive_step_unchanged")
	}
	rec.Add(eventProgressiveAdvanced, progressiveAdvanced{Step: step})
	return rec.speak(input, contract.CategoryInstruction, words)
}

// watchArrival hands the aircraft to Tower when it has reached the runway it
// was taxied to, without waiting to be told.
//
// It wants the aircraft stopped as well as arrived. An aeroplane still rolling
// toward the line has not finished arriving, and a handoff spoken while it is
// moving is one the pilot answers with a readback they then have to interrupt
// to stop.
func (m *Module) watchArrival(ctx context.Context, rec *recorder, state State, field *diagram, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" {
		// Gone, away being crossed, or already offered. None of them is an
		// aircraft to hand over again.
		return contract.Outcome{}, false, nil
	}
	if state.RouteWatch.stopOutstanding() {
		// Stopped by the guard at a runway it was not sent to this way. Told to
		// hold position and then to contact Tower, it would be Tower's aircraft
		// somewhere Tower does not expect one. Its way on comes first.
		return contract.Outcome{}, false, nil
	}
	// Both runways this taxi can end at, and this used to watch only one.
	//
	// A taxi across a runway carries two: the hold short in the way, and the
	// destination at the end. Watching the hold short alone is right for as
	// long as the aircraft is still short of it, and the ordinary flow keeps it
	// right — Tower crosses the aeroplane and hands it back, and the reissued
	// taxi names the next runway. An aircraft that crosses without being
	// crossed breaks out of that: the hold short it busted is never retired, so
	// this watched a runway behind the aeroplane while it taxied to its
	// departure runway and stopped there, and nothing handed it over.
	//
	// The pilot's own report had the same blind spot and is fixed with this, in
	// holdShortReport. Fixing one and not the other would make the two halves
	// of this answer differently depending on which came first, which is the
	// thing the note above says a controller must not do.
	ownshipPosition := input.World.Ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	// A hold line off the route counts only for an aircraft that has left the
	// route, which is the pilot who took another way to the runway. At CYOW
	// AC21 was told to hold position on Echo for traffic, a quarter of a mile
	// short of the 07 hold line it was taxiing to, and stopped 118 metres from a
	// hold line for 32 on another taxiway. Ground read that as arriving at the
	// departure runway and handed it to Tower as a departure, so Tower had no
	// crossing to give when the pilot asked to cross 07. An aircraft on its
	// route reaches the hold lines on it, and one Ground stopped for traffic has
	// not arrived anywhere.
	offRoute := field.metersFromRoute(instruction.Path, input.World.Ownship) > offRouteMeters &&
		state.SpacingHeld == ""
	onPath := make(map[string]bool, len(instruction.Path))
	for i, id := range instruction.Path {
		// Where a route begins is not where it arrives. One that starts by
		// turning back from a hold line has that line on it, and an aircraft
		// told to leave it had reached its runway (G92).
		if i > 0 || len(instruction.Path) == 1 {
			onPath[id] = true
		}
	}
	for _, arrival := range arrivalsFor(instruction) {
		// Any holding position protecting the runway, not only the one the
		// route happened to plan through. A field of this size has several ways
		// onto one runway, a pilot stops at whichever the taxi actually
		// reached, and an aircraft that is demonstrably at a hold line for the
		// runway it was sent to has arrived at it whichever line that is.
		runway, charted := field.surface.FindRunway(arrival.runway)
		if !charted {
			continue
		}
		nearest := math.MaxFloat64
		for _, hold := range field.holdsFor(runway, arrival.runway) {
			if !onPath[hold.ID] && !offRoute {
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
		// Stopped at a runway it has to cross is asking for the crossing; stopped
		// at the runway it is departing is not yet asking for takeoff, which the
		// pilot says when they are ready.
		outcome, err := m.handOffToTower(ctx, rec, input, arrival.runway,
			arrival.purpose, instruction.Destination, instruction.Intersection,
			arrival.purpose == handoffForCrossing, cancelReadbackTimer(instruction.ID))
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// watchParked ends a taxi to a stand, or anywhere that is not a runway, once
// the aircraft is stopped where it was sent (G-2, docs/architecture/
// exploration.md).
//
// A taxi to a runway ends with Tower. One to a gate had no end at all: the
// instruction stayed in force with the aircraft parked on its stand, and
// Ground, which offers a new taxi only when none is in force, offered nothing
// again. A pilot turning round, or repositioning, could not ask for a runway
// by button. Arriving is something the console can see, as it is at a hold
// line, and nobody has to report it.
func (m *Module) watchParked(ctx context.Context, rec *recorder, field *diagram, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	ownshipPosition := input.World.Ownship.Position()
	if instruction.DestinationRunway || instruction.DestinationNode == "" || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	node, known := field.nodes[instruction.DestinationNode]
	if !known {
		return contract.Outcome{}, false, nil
	}
	// A stand is reached on it, as standAt reads one, never at the hold-line
	// allowance: stands sit a wingspan apart across an apron, and into San
	// Diego AAL2438, stopped where it vacated 27, was 112 metres from Gate 7
	// and had "arrived" before it moved.
	reach := float64(arrivedMeters)
	if node.Kind == contract.SurfaceParking {
		reach = atStandMeters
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

// arrivalsFor is the hold short in the way and the runway at the end, in that
// order.
//
// The hold short first because it is the nearer of the two on any route that
// has both, so an aircraft stopped at it is answered about the runway in front
// of it rather than the one beyond. They are the same runway on a taxi straight
// to a departure runway, and that is one entry rather than two.
func arrivalsFor(instruction TaxiInstruction) []arrival {
	var out []arrival
	if instruction.HoldShort != "" {
		purpose := handoffForDeparture
		if !sameRunway(instruction.Destination, instruction.HoldShort) {
			purpose = handoffForCrossing
		}
		out = append(out, arrival{instruction.HoldShort, purpose})
	}
	if instruction.DestinationRunway && !sameRunway(instruction.Destination, instruction.HoldShort) {
		// The runway they were taxied to. Reaching it is a departure whatever
		// happened at the hold short behind them.
		out = append(out, arrival{instruction.Destination, handoffForDeparture})
	}
	return out
}

// watchHoldShort is the runway-boundary monitor. A hold short that the aircraft
// is not honouring is the one thing on this frequency that cannot wait for the
// pilot to call.
func watchHoldShort(rec *recorder, field *diagram, state State, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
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
	case meters <= incursionMeters && !sameRunway(state.AlertedRunway, instruction.HoldShort):
		rec.Add(eventIncursionObserved, incursionObserved{Runway: instruction.HoldShort})
		outcome, err := rec.speak(input, contract.CategorySafetyAlert,
			holdPositionWords(input.Flight.Callsign, instruction.HoldShort))
		return outcome, true, err
	case meters > incursionClearMeters && state.AlertedRunway != "":
		// Properly clear again, so the alert is rearmed. The gap between the
		// two distances is deliberate: an aircraft parked on the hold line must
		// not flip between alerted and clear on every telemetry tick.
		rec.Add(eventIncursionCleared, incursionCleared{Runway: state.AlertedRunway})
	}
	return contract.Outcome{}, false, nil
}

// nextStep is the one thing to do next, worked out from where the aircraft
// actually is rather than from how far along Ground last assumed it was.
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

// handleTimer is Ground noticing that something it is waiting for has not
// happened.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	callsign := input.Flight.Callsign
	switch input.Timer.Kind {
	case timerAnswerDue:
		// The one timer here that is not a deadline about the pilot. It is
		// this controller's own note that it owes somebody an answer, and it
		// comes due immediately: the waiting it exists for is the model's.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.Taxi == nil || state.Taxi.ReadBack {
			return rec.Silent("ground_readback_already_complete")
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(max(input.Timer.ArmedAtTurn, state.PassedTurn)) {
			return rec.Silent("ground_pilot_is_already_answering",
				readbackTimer(state.Taxi.ID, input.Since(), state.Taxi.Words()))
		}
		if input.Timer.ID != contract.ReadbackTimerID(state.Taxi.ID) {
			return rec.Silent("ground_stale_readback_timer")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when Ground decided was running while the model thought, and on CYOW
		// a twenty-one-second judgement spent it all: "verify taxi
		// instructions" went out two seconds before the instruction finished
		// playing. Nobody can be late reading back what they have not heard.
		// The delivery result restarts the clock with the full window, and a
		// failed one withdraws the instruction; this one only keeps a lost
		// result from leaving the instruction unwatched.
		if !state.Taxi.Heard {
			return rec.Silent("ground_instruction_not_yet_heard",
				readbackTimer(state.Taxi.ID, input.Since(), state.Taxi.Words()))
		}
		if !input.OnFrequency() {
			// The aircraft is not listening here any more. Asking again would
			// be transmitting into an empty channel.
			return rec.Silent("aircraft_not_addressable_on_ground_frequency")
		}
		if state.HandedToTower || state.AwayAtTower != "" {
			// Tower's now. Into Sydney Ground said "contact Tower" and then
			// "verify taxi instructions" twice, about a taxi to the runway the
			// aircraft had been handed over at.
			return rec.Silent("ground_handed_to_tower")
		}
		if state.Taxi.Reminders >= maxReadbackReminders {
			// Bounded on purpose. A controller repeating one instruction
			// forever is a controller nobody else on the frequency can talk
			// over, and the hold short stands whether or not it was read back.
			return rec.Silent("ground_readback_unacknowledged")
		}
		instruction := *state.Taxi
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: instruction.ID})
		asking := verifyReadbackWords(callsign, instruction.Words())
		return rec.speak(input, contract.CategoryInstruction, asking,
			readbackTimer(instruction.ID, input.Since(), asking))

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
		// Nobody answered. The aircraft is at the hold short of a runway that
		// is not Ground's, and leaving it there because a position this console
		// may not even host said nothing is worse than sending it.
		return m.sendToTower(ctx, rec, state, input, state.OfferedToTower)

	default:
		return rec.Silent("ground_timer_not_recognised")
	}
}

// Taxiing aircraft one behind the other.
//
// A taxi instruction behind traffic says "follow" when it is issued, and that
// covers the queue Ground can see at the time. It does not cover the one that
// forms afterwards: in the four-aircraft convoy replay out of Ottawa, AC24 was
// cleared to the runway while AC23 was still on the gate, then taxied a quarter
// faster and ran up to four metres behind it. Nobody said anything, because
// nothing watched an aircraft already taxiing close on another.
//
// So Ground watches the space ahead of an aircraft it is taxiing. Moving, with
// another aircraft on the ground close ahead along its heading, it is stopped —
// "hold position, traffic ahead" — and when the gap has opened again it is
// told to continue. The pilot keeps their own spacing in a queue; this is the
// controller stepping in when they are about to run out of it.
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
		// A hold short of the stand is watchRamp's, and ends when the
		// departure has gone rather than when there is room.
		//
		// Tower's now — given, or lent to cross — and so is whatever it does
		// next. In the convoy rerun
		// AC24 was handed over still held behind an A330, and five seconds
		// later Ground told it "continue taxi" — over Tower, about a taxi that
		// had ended at the runway.
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	callsign := input.Flight.Callsign
	ahead, meters, found := trafficAhead(field, state, input)
	if state.SpacingHeld != "" {
		if found && meters < spacingResumeMeters {
			return contract.Outcome{}, false, nil
		}
		rec.Add(eventSpacingResumed, spacingResumed{Meters: meters})
		outcome, err := rec.instruct(input, contract.CategoryInstruction, address(callsign, line("continue_taxi")),
			[]contract.Element{contract.Actionless(contract.ElementContinueTaxi)})
		return outcome, true, err
	}
	if ownship.GroundspeedKts <= spacingMovingKts || !found || meters >= spacingHoldMeters {
		return contract.Outcome{}, false, nil
	}
	if state.Taxi != nil && state.Taxi.DestinationRunway && nearDestination(field, *state.Taxi, ownship) {
		// The queue at the runway is Tower's. Out of Montreal AC21 rolled up
		// behind a DH8D at the 24L hold line and heard "hold position, DH8D
		// ahead" and, two seconds later, "contact Tower": a pilot closing on
		// the aircraft in front of them at the holding point is lining up to
		// go, and the handoff is the instruction.
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventSpacingHeld, spacingHeld{TrackID: ahead.ID, Meters: meters, At: input.Since()})
	words := line("hold_position_traffic_ahead")
	if described := strings.TrimSpace(ahead.AircraftType); described != "" {
		words = line("hold_position_ahead", "traffic", described)
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction, address(callsign, words), []contract.Element{contract.Actionless(contract.ElementHoldPosition)})
	return outcome, true, err
}

// trafficAhead is the nearest aircraft on the ground ahead of this one along
// its heading, and how far.
//
// Only traffic that is there and in the way counts. Into San Diego on 30
// November DAL894 was stopped for "B38M ahead" 24 seconds after that B38M had
// parked and gone, and never sent on: a stopped aircraft facing anything
// within 250 metres, parked at a gate beside the lane or waiting off the
// route, was held until the anything moved. SWA2187, pushed back into the
// lane DAL894 was cleared down, was waiting on DAL894's reserved route, and
// SKW3163 queued behind it: Gate 47 to the runway was shut for an hour
// (G84). So a target whose reports have stopped is not traffic ahead, and
// with a cleared route only a target on it is.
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
		if track.Class == contract.TrackStaleParticipant ||
			(track.Observed() && !track.Fresh(input.Since(), trafficFreshness)) {
			continue
		}
		if field != nil && route != nil {
			if _, _, on := placeOnRoute(field, track, route); !on {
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

// resumeHeldTaxi is the taxi a hold for traffic was keeping back, issued once
// the traffic is out of the way.
//
// "Hold position, traffic on E" is a promise that the taxi follows, and Ground
// has to keep it unasked: out of Montreal AC21 was held, read the hold back,
// and heard nothing more until it asked again a minute and a half later. The
// request the pilot made is still open (taxiHeldForTraffic keeps it), so the
// route is planned again from it each time the world changes. Still blocked is
// said nothing about: the pilot was told once, and repeating the hold on every
// position report is noise. Clear, the instruction goes out as it would have.
func (m *Module) resumeHeldTaxi(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if state.openTaxiConversation(input.Since()) == nil {
		return contract.Outcome{NoActionReason: "ground_held_request_expired"}, nil
	}
	if !input.World.Ownship.OnGround {
		return contract.Outcome{NoActionReason: "ground_held_aircraft_airborne"}, nil
	}
	attempt := &recorder{}
	outcome, err := m.taxi(ctx, attempt, state, input, judgement{Intent: intentTaxiRequest, Confidence: 1})
	if err != nil {
		return contract.Outcome{}, err
	}
	for _, event := range outcome.Events {
		if event.Kind == eventTaxiIssued {
			return outcome, nil
		}
	}
	if rerouted, decided, err := m.rerouteHeld(ctx, state, input); decided || err != nil {
		return rerouted, err
	}
	return contract.Outcome{NoActionReason: "ground_still_held_for_traffic"}, nil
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

// watchRunwayChange sends a departure taxiing to the runway in use to the new
// one when the field turns round (#1225).
//
// The runway in use is the field's, decided from its flows and its weather,
// and a new METAR can change it while an aircraft is on its way to the old
// one. Left alone, Ground handed it to Tower at a runway the field had stopped
// departing. The taxi is issued again from where the aircraft is, as a taxi
// the pilot asked for would be, with "runway change" before it, and needs its
// readback like any other.
//
// Only a taxi sent to the runway in use is moved: a runway the pilot asked for
// that was not it is the pilot's request and stands. An aircraft already
// offered or given to Tower is Tower's. A new route the traffic would hold,
// or that cannot be routed, is not said: the aircraft keeps the instruction it
// has, and Ground tries again on the next report rather than stopping a moving
// aeroplane to tell it so.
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
	judged := judgement{Intent: intentTaxiRequest, Confidence: 1,
		Slots: contract.Slots{"destination": "runway " + now}}
	trial := &recorder{}
	outcome, err := m.taxiWith(ctx, trial, state, input, judged, runwayChangeWords())
	if err != nil {
		return contract.Outcome{}, true, err
	}
	if !issues(outcome) {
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
