package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe is Tower looking out of the window rather than answering a radio
// call.
//
// Everything here is about one thing: the runway this aircraft has, and when it
// stops needing it. Giving a runway back is not a transmission, so it happens
// whether or not the pilot is still listening on this frequency — an aircraft
// that has landed and switched to Ground must not leave the pavement held.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if departing(state) && state.HoldsPavement == "" && !input.World.Ownship.OnGround && state.HandedTo == "" {
		// Lined up or held short, and now flying: it left without the takeoff
		// clearance this position was still waiting to give. It is a departure
		// in the air all the same, and the one thing left to do is send it on.
		return m.departed(ctx, &recorder{}, state, input)
	}
	if out, seen, err := m.seenGoingAround(ctx, state, input); seen || err != nil {
		return out, err
	}
	if standing := state.Clearance; standing != nil && standing.Kind == ClearanceLineUp && state.HoldsPavement == "" {
		return m.waitingOnTheRunway(ctx, state, input, *standing)
	}
	if continuing := state.Continuing; continuing != nil && state.HoldsPavement == "" && state.Clearance == nil {
		return m.workTheContinuingArrival(ctx, state, input, *continuing)
	}
	if held := state.HeldShort; held != nil && state.HoldsPavement == "" && state.Clearance == nil {
		return m.workTheHeldDeparture(ctx, state, input, *held)
	}
	// Refused, or lent here and already talking to this position: either way
	// the aircraft at the line is waiting for Tower, not the other way round.
	// A record from before Held was kept has only the contact to go on.
	if crossing := state.Crossing; crossing != nil && (crossing.Held || state.ContactEstablished) &&
		crossing.Issued == "" && state.HoldsPavement == "" && state.Clearance == nil {
		return m.workTheHeldCrossing(ctx, input, *crossing)
	}
	if state.GoAroundIssued && state.HoldsPavement == "" && state.HandedTo == "" && input.World.Ownship.OnGround {
		return m.landedAfterGoAround(ctx, state, input)
	}
	if state.HoldsPavement == "" {
		return contract.Outcome{NoActionReason: "tower_holds_no_runway_for_this_aircraft"}, nil
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		rec := &recorder{}
		rec.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: issue})
		return rec.Silent("tower_surface_unavailable")
	}
	// Placed by the end this position cleared, not by the pavement key. At a
	// field with parallels "15/33" names two runways; resolving it found 15L,
	// and an aircraft crossing 15R four metres from its centreline was never
	// seen to start (T5).
	on, resolved := runwayFor(surface, State{ExpectedRunway: state.HoldsPavement}, saidRunway(state), "")
	if !resolved {
		return contract.Outcome{NoActionReason: "tower_cannot_place_the_runway_it_holds"}, nil
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable {
		return contract.Outcome{NoActionReason: "tower_has_no_usable_position"}, nil
	}
	rec := &recorder{}

	switch state.HoldPurpose {
	case purposeCrossing:
		// Getting on has to happen before getting off means anything.
		//
		// This used to be distance alone — inside the margin was "on the
		// runway", outside it was "across" — and that cannot tell a crossing
		// in progress from one that has not started. An aircraft correctly
		// holding short of CYYZ 15L is 132 metres from the centreline and 101
		// metres clear of the pavement, which is inside the margin, so it read
		// as permanently mid-crossing: the release never fired, the runway was
		// never given back, and a live aeroplane sat at the line while this
		// committed the same no-op ninety-five times.
		//
		// So the aircraft is watched onto the pavement first. Until it has
		// been there, being near the runway is what holding short looks like.
		if meters <= onTheRunwayMeters {
			if state.Crossing == nil || state.Crossing.Started {
				return rec.Silent("tower_crossing_still_on_the_runway")
			}
			rec.Add(eventCrossingStarted, crossingStarted{Runway: saidRunway(state)})
			return rec.Silent("tower_crossing_under_way")
		}
		if state.Crossing != nil && !state.Crossing.Started && !leftTheLine(*state.Crossing, meters) &&
			!overTheRunway(*state.Crossing, on.runway, input.World.Ownship) {
			// Near the runway and never on it. This is an aeroplane waiting at
			// the line, which is where Ground put it and where it stays until
			// this position clears it across.
			return rec.Silent("tower_crossing_not_started")
		}
		crossing := Crossing{}
		if state.Crossing != nil {
			crossing = *state.Crossing
		}
		if !acrossAndClear(surface, crossing, on.runway, input.World.Ownship, meters) {
			return rec.Silent("tower_crossing_still_on_the_runway")
		}
		if state.Crossing != nil && state.Crossing.HoldShort != "" {
			// Across, and at the hold line of the runway it is departing
			// from: the pavement comes back, the aircraft stays (T32).
			return m.keptToDepart(ctx, rec, state, input, *state.Crossing)
		}
		// Across. The pavement comes back and so does the aircraft: Ground
		// lent it for this and has a taxi to finish.
		return m.released(ctx, rec, state, input, reasonCrossingComplete, contract.RoleGround)

	case purposeDeparture:
		if input.World.Ownship.OnGround {
			return rec.Silent("tower_departure_still_on_the_ground")
		}
		// Airborne. The runway is free the moment it is, and the aircraft
		// belongs to whoever works the airspace above the field.
		return m.released(ctx, rec, state, input, "departure_airborne", contract.RoleDeparture)

	case purposeArrival:
		if !input.World.Ownship.OnGround {
			return m.watchApproach(ctx, rec, state, input, on, meters)
		}
		// On the ground it is in front of nobody: the next departure may line
		// up behind it as it rolls out (T26).
		m.giveSpot(ctx, input, on.spoken)
		if reason, rolling := rollingOut(rec, state, input.World.Ownship, meters); rolling {
			return rec.Silent(reason)
		}
		return m.released(ctx, rec, state, input, "arrival_vacated", contract.RoleGround)

	default:
		return rec.Silent("tower_runway_held_for_no_known_purpose")
	}
}

// leftTheLine is a crossing aircraft that has gone from where it was cleared
// across without ever being seen on the pavement: farther from the runway than
// any hold line, and than it was when it was cleared.
//
// Being seen on the runway is how a crossing is known to have begun, and two
// kinds never are. At Long Beach the taxi to 30 goes round the end of 26L, 280
// metres past its threshold. At Burbank the only hold line for 26 on the way to
// 15 is on the far side, and the aircraft was across before it was cleared.
// Both held the runway for two hours, and everything behind them waited (T56,
// #1402). An aircraft waiting at its line stays where it is, and one still
// taxiing up to it is getting closer.
func leftTheLine(crossing Crossing, meters float64) bool {
	return crossing.Issued != "" && meters > heldShortMeters && meters > crossing.IssuedMeters+vacatedMeters
}

// released gives the pavement back and sends the aircraft to whoever has it
// next. The handoff is a transmission and the release is not, so an aircraft
// that has left this frequency still frees the runway.
func (m *Module) released(ctx context.Context, rec *recorder, state State, input contract.Input, reason string, next contract.Role) (contract.Outcome, error) {
	if !m.give(ctx, input, state.HoldsPavement) {
		return rec.Silent("tower_runway_release_failed")
	}
	rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: reason})
	return m.handOn(ctx, rec, state, input, next)
}

// keptToDepart ends a crossing whose clearance stopped the aircraft at its
// departure runway: the crossed runway is given back, the aircraft is
// expected for the next one, and Ground is told its taxi is over so it does
// not go on waiting for the aircraft to come back.
func (m *Module) keptToDepart(ctx context.Context, rec *recorder, state State, input contract.Input, crossing Crossing) (contract.Outcome, error) {
	if !m.give(ctx, input, state.HoldsPavement) {
		return rec.Silent("tower_runway_release_failed")
	}
	rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: reasonCrossingComplete})
	rec.Add(eventExpectedRunway, expectedRunway{Runway: crossing.HoldShort, Intersection: crossing.Intersection})
	rec.coordinate(coordinationTaxiComplete, contract.RoleGround, runwayCoordination{
		Runway: crossing.Runway, Callsign: input.Flight.Callsign,
		Purpose: handoffForDeparture, Destination: crossing.HoldShort,
	})
	return rec.Silent("tower_crossing_complete_kept_to_depart")
}

// departing is an aircraft this position has as a departure: held short for
// the runway, lined up on it, cleared off it, or holding it to leave.
func departing(state State) bool {
	if standing := state.Clearance; standing != nil &&
		(standing.Kind == ClearanceLineUp || standing.Kind == ClearanceTakeoff) {
		return true
	}
	return state.HeldShort != nil || state.HoldPurpose == purposeDeparture
}

// departed is a departure found in the air, whatever brought this position to
// look: the runway it holds goes back, and the aircraft goes to Departure
// (FAA JO 7110.65 3-9-9) rather than being read as an arrival because it is
// airborne on a tower frequency.
func (m *Module) departed(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.HoldsPavement != "" {
		return m.released(ctx, rec, state, input, "departure_airborne", contract.RoleDeparture)
	}
	if state.HandedTo != "" && state.Handoff != "" && input.OnFrequency() {
		// Still here after being sent on: the same instruction again.
		return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid), state.handoffElements())
	}
	return m.handOn(ctx, rec, state, input, contract.RoleDeparture)
}

// handOn sends the aircraft to the next position, once.
func (m *Module) handOn(ctx context.Context, rec *recorder, state State, input contract.Input, next contract.Role) (contract.Outcome, error) {
	if next == "" || state.HandedTo != "" || !input.OnFrequency() {
		return rec.Silent("tower_runway_released")
	}
	// The name alone where the field publishes several positions for the role.
	// A pilot told "contact Ground" looks the number up; one told nothing does
	// not know they have been released.
	channel, _ := m.channelFor(ctx, input, next)
	name, station := positionName(next), contract.StationOn(ctx, m.stations, input.Station.Facility, next, channel)
	if lent, found := m.lender(ctx, state, input, next); found {
		// A crossing goes back to the position that lent it, which has
		// its taxi to finish, wherever the far side of the runway is.
		channel, station = lent.FrequencyHz, lent.ID
	}
	if host, combined := m.hostOf(ctx, input, station); combined {
		// A seat worked from the centre's channel is the centre to the pilot.
		name = literal(overheadName(host))
	}
	if next == contract.RoleDeparture && channel == 0 {
		// No Departure here: the radar position over the field is.
		if over, found := m.overhead(ctx, input); found {
			next, channel, name, station = over.Role, over.FrequencyHz, literal(overheadName(over)), over.ID
		}
	}
	words := handOnWords(input.Flight.Callsign, name, channel, input.Station.FrequencyHz, m.standard(ctx, input))
	said := contract.PhraseOf(words)
	rec.Add(eventHandedOff, handedOff{To: next, FrequencyHz: channel, Words: said.Text, Said: said.Said})
	rec.coordinateAt(coordinationHandoff, next, station, runwayCoordination{
		Runway: saidRunway(state), Callsign: input.Flight.Callsign,
	})
	return rec.instruct(input, contract.CategoryInstruction, words, contract.ContactElements(string(next), channel, input.Station.FrequencyHz))
}

// watchApproach is the one thing on this frequency that cannot wait for the
// pilot to call: an aircraft on short final to a runway that is not clear.
//
// It is deliberately narrow. A go-around is expensive and a spurious one is
// worse than late, so it needs an aircraft close in, on the pavement's
// centreline, and something else physically on that pavement.
func (m *Module) watchApproach(ctx context.Context, rec *recorder, state State, input contract.Input, on pavement, meters float64) (contract.Outcome, error) {
	if state.GoAroundIssued || meters > goAroundMeters {
		return rec.Silent("tower_arrival_still_inbound")
	}
	track, busy := m.landingTraffic(ctx, on, input)
	if !busy {
		return rec.Silent("tower_arrival_still_inbound")
	}
	if !input.OnFrequency() {
		// The one transmission that matters, and the aircraft is not listening
		// here. Nothing this controller can say reaches them.
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	rec.Add(eventGoAroundIssued, goAroundIssued{
		Runway: saidRunway(state), Reason: "runway_occupied", Traffic: track.Callsign,
	})
	if m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: "go_around"})
	}
	return rec.instruct(input, contract.CategorySafetyAlert,
		goAroundWords(input.Flight.Callsign, reasonTrafficOnRunway), goAround())
}

// landedAfterGoAround is an arrival this position sent around that landed
// anyway. The runway went back when the go-around was issued, so nothing here
// held it and nothing watched the aircraft roll out: into Chengdu it vacated
// 20L and was never sent to Ground (T37). It is worked as any arrival is
// once it is off — the runway it was sent around from is where it is — and
// handed to Ground when clear of it.
func (m *Module) landedAfterGoAround(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: state.WentAroundFrom}, state.WentAroundFrom, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_sent_around_from")
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable {
		return rec.Silent("tower_has_no_usable_position")
	}
	if reason, rolling := rollingOut(rec, state, input.World.Ownship, meters); rolling {
		return rec.Silent(reason)
	}
	return m.handOn(ctx, rec, state, input, contract.RoleGround)
}

// saidRunway is the end this aircraft was given, rather than the name of the
// whole pavement the authority is held under. A record of a go-around on 25
// should not read as one on 07 because the field writes that end first.
func saidRunway(state State) string {
	// A crossing names the end Ground asked about. It borrowed the aeroplane
	// for "14" and is expecting "14" back; handing it the whole pavement name
	// is an answer about a runway it does not think it lent out.
	if state.Crossing != nil && state.Crossing.Runway != "" {
		return state.Crossing.Runway
	}
	if state.Clearance != nil && samePavement(state.Clearance.Pavement, state.HoldsPavement) {
		return state.Clearance.Runway
	}
	if state.HoldsPavement != "" {
		return state.HoldsPavement
	}
	// The pavement has already been given back, which is the ordinary case by
	// the time a pilot says they are clear of it. The clearance still knows
	// which runway they were on.
	if state.Clearance != nil {
		return state.Clearance.Runway
	}
	return state.WentAroundFrom
}

func positionName(role contract.Role) contract.Words {
	switch role {
	case contract.RoleGround:
		return line("position_ground")
	case contract.RoleDeparture:
		return line("position_departure")
	default:
		return literal(string(role))
	}
}

// handleTimer is Tower noticing that a clearance it issued has not been read
// back.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerReleaseDue:
		// Silence is not a refusal: the departure goes.
		return m.releaseGiven(ctx, rec, state, input, input.Timer.ID, "unanswered")

	case timerAnswerDue:
		// The one timer here that is not a deadline about the pilot. It is
		// this controller's own note that it owes somebody an answer, and it
		// comes due immediately: the waiting it exists for is the model's.
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.Clearance == nil || state.Clearance.ReadBack {
			return rec.Silent("tower_readback_already_complete")
		}
		if id := input.Timer.ID; strings.HasSuffix(id, ":readback") &&
			id != readbacks.Arm(state.Clearance.ID, input.Since()).ID {
			// A deadline for a clearance since replaced. Out of Incheon the
			// first line-up-and-wait's timer fired 0.6 seconds after the
			// takeoff clearance that replaced it and said "verify readback"
			// about the takeoff clearance, and the reissued line-up's fired
			// four seconds after the takeoff was said again (T34). The
			// clearance standing has a deadline of its own.
			return rec.Silent("tower_readback_timer_superseded")
		}
		// The cockpit has not said the words have played yet. The deadline set
		// when this position decided was running while the model thought and
		// the reply queued; at CYOW Ground's ran out two seconds before its
		// instruction finished playing, and "verify" followed it at once.
		// Nobody can be late reading back what they have not heard. The
		// delivery result restarts the clock with the full window; this only
		// keeps a lost result from leaving the instruction unwatched.
		if !state.Clearance.Heard {
			return rec.Silent("tower_clearance_not_yet_heard",
				readbacks.Arm(state.Clearance.ID, input.Since()))
		}
		// The pilot is already answering: a transmission of theirs has been
		// captured since this deadline was set and is still being transcribed
		// or judged. Reminding them now would be answering somebody
		// mid-sentence, so the clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("tower_pilot_is_already_answering",
				readbacks.Arm(state.Clearance.ID, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_tower_frequency")
		}
		if state.Clearance.Reminders >= maxReadbackReminders {
			// Bounded. The clearance stands and the runway stays theirs until
			// it expires or they use it; saying it a third time helps nobody.
			return rec.Silent("tower_readback_unacknowledged")
		}
		clearance := *state.Clearance
		rec.Add(eventReadbackOverdue, readbackOverdue{ID: clearance.ID})
		return rec.speak(input, contract.CategoryClearance,
			verifyReadbackWords(input.Flight.Callsign, clearance.Words()),
			readbacks.Arm(clearance.ID, input.Since()))

	default:
		return rec.Silent("tower_timer_not_recognised")
	}
}

// reasonCrossingComplete is the runway given back because the aircraft is
// across it.
const reasonCrossingComplete = "crossing_complete"

// waitingOnTheRunway is an aircraft lined up and waiting, watched until the
// runway is its to roll on.
//
// The takeoff clearance is this position's to give without being asked: the
// pilot was told to wait, and a pilot told to wait is not the one who knows when
// the aircraft ahead is gone. It is given when nothing else is on the pavement,
// nothing is on final to it, and the authority lets this aircraft have it — the
// same three questions a takeoff clearance asked for is answered by.
func (m *Module) waitingOnTheRunway(ctx context.Context, state State, input contract.Input, waiting Clearance) (contract.Outcome, error) {
	rec := &recorder{}
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	if !waiting.ReadBack && waiting.Reminders < maxReadbackReminders {
		// One clearance at a time. Out of Incheon "line up and wait" was
		// reissued for a readback with no runway in it, and the takeoff
		// clearance followed sixteen seconds later with that still
		// unanswered. The line-up readback then arrived after the takeoff
		// clearance, was checked against it, and was told "negative" — four
		// transmissions from Tower in twelve seconds (T34). The takeoff
		// clearance waits for the line-up to be read back; a pilot who never
		// answers it is cleared once the reminders are spent, rather than
		// held on the runway forever.
		return rec.Silent("tower_line_up_not_read_back")
	}
	// Still waiting there: the spot stays this aircraft's.
	m.takeSpot(ctx, input, waiting.Runway)
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: waiting.Pavement}, waiting.Runway, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_lined_up")
	}
	if _, busy := m.occupantAhead(ctx, on, input); busy {
		return rec.Silent("tower_line_up_runway_still_occupied")
	}
	if _, _, inbound := departureFinal(on, input); inbound {
		return rec.Silent("tower_line_up_traffic_on_final")
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	if _, behind := m.wakeAhead(ctx, input, on, initial); behind {
		return rec.Silent("tower_line_up_wake_turbulence")
	}
	if _, taken, _ := m.take(ctx, input, on, purposeDeparture, departureHold); !taken {
		return rec.Silent("tower_line_up_runway_still_held")
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeDeparture})
	return m.clearForTakeoff(ctx, rec, state, input, on, initial)
}

// heldShortMeters is how far from the runway a departure can be and still be
// the one waiting at its hold line.
const heldShortMeters = 300

// workTheHeldDeparture is a departure this position held short, worked as the
// runway clears without the pilot having to call again.
//
// At Ottawa the departure was told "hold short of runway three two, traffic
// two mile final", the DH8D landed and turned off, and nothing more was said
// until the pilot asked again four minutes later. A tower works its departure
// queue: it lines the aircraft up behind the landing traffic once that is on
// the runway rolling out (FAA JO 7110.65 3-9-4), and clears it for takeoff when
// the runway is free — the same three questions a takeoff clearance is asked
// with, put on every position report instead of on the next call.
func (m *Module) workTheHeldDeparture(ctx context.Context, state State, input contract.Input, held HeldShort) (contract.Outcome, error) {
	rec := &recorder{}
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	if !input.World.Ownship.OnGround {
		return rec.Silent("tower_held_departure_not_on_the_ground")
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: held.Pavement}, held.Runway, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_held_short")
	}
	if meters, measurable := metersFromRunway(on.runway, input.World.Ownship); !measurable || meters > heldShortMeters {
		// Taxied away from the line: not waiting for this runway any more.
		return rec.Silent("tower_held_departure_not_at_the_runway")
	}
	if _, queued := queuedBehind(on, input); queued {
		// Second at the line: the one ahead goes first.
		return rec.Silent("tower_held_departure_behind_another")
	}
	if _, _, inbound := departureFinal(on, input); inbound {
		return rec.Silent("tower_held_departure_traffic_on_final")
	}
	if track, busy := m.occupant(ctx, on.runway, input); busy {
		if rolling(track) {
			return m.lineUp(ctx, rec, state, input, on, track.Callsign)
		}
		return rec.Silent("tower_held_departure_runway_occupied")
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	if leader, behind := m.wakeAhead(ctx, input, on, initial); behind {
		return m.lineUp(ctx, rec, state, input, on, leader.Callsign)
	}
	if _, claimed := m.takeSpot(ctx, input, on.spoken); !claimed {
		// Somebody else is next: a departure lined up, or an arrival cleared.
		return m.lineUp(ctx, rec, state, input, on, "")
	}
	standing, taken, _ := m.take(ctx, input, on, purposeDeparture, departureHold)
	if !taken {
		if standing.FlightID != "" && standing.Purpose == purposeDeparture {
			return m.lineUp(ctx, rec, state, input, on, standing.FlightID)
		}
		m.giveSpot(ctx, input, on.spoken)
		return rec.Silent("tower_held_departure_runway_still_held")
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeDeparture})
	return m.clearForTakeoff(ctx, rec, state, input, on, initial)
}

// workTheContinuingArrival clears an arrival that was told to continue the
// moment its runway is free, and sends it around if it reaches short final
// with the runway still not.
//
// "Continue" is a promise that the landing clearance is coming (FAA JO 7110.65
// 3-10-5). Into Toronto AC21 was told "runway three three left, continue,
// traffic on the runway" on a four-mile final; the traffic turned off, and
// nothing here was waiting for that: every look after it said "holds no runway
// for this aircraft", and the pilot was never cleared to land (T28).
func (m *Module) workTheContinuingArrival(ctx context.Context, state State, input contract.Input, continuing Continuing) (contract.Outcome, error) {
	rec := &recorder{}
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	if input.World.Ownship.OnGround {
		return rec.Silent("tower_continuing_arrival_on_the_ground")
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: continuing.Pavement}, continuing.Runway, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_continued")
	}
	if track, busy := m.landingTraffic(ctx, on, input); busy {
		meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
		if measurable && meters <= goAroundMeters && !state.GoAroundIssued {
			rec.Add(eventGoAroundIssued, goAroundIssued{
				Runway: continuing.Runway, Reason: "runway_occupied", Traffic: track.Callsign,
			})
			return rec.instruct(input, contract.CategorySafetyAlert,
				goAroundWords(input.Flight.Callsign, reasonTrafficOnRunway), goAround())
		}
		return rec.Silent("tower_continuing_arrival_runway_occupied")
	}
	if track, tooClose := tooCloseBehind(on, input); tooClose && !state.GoAroundIssued {
		rec.Add(eventGoAroundIssued, goAroundIssued{
			Runway: continuing.Runway, Reason: "too_close_behind_landing_traffic", Traffic: track.Callsign,
		})
		return rec.instruct(input, contract.CategorySafetyAlert,
			goAroundWords(input.Flight.Callsign, reasonTrafficLanding), goAround())
	}
	if _, _, ahead := landingAhead(on, input); ahead {
		// The arrival ahead has not landed yet (T35).
		return rec.Silent("tower_continuing_arrival_traffic_ahead")
	}
	if tooFarToLand(on, input.World.Ownship) {
		// Not near enough the runway to be cleared onto it yet (T47).
		return rec.Silent("tower_continuing_arrival_still_far_out")
	}
	if _, claimed := m.claimSpot(ctx, input, on.spoken, purposeArrival, arrivalHold); !claimed {
		// A departure is lined up and waiting, and goes first.
		return rec.Silent("tower_continuing_arrival_departure_lined_up")
	}
	if _, taken, _ := m.take(ctx, input, on, purposeArrival, arrivalHold); !taken {
		m.giveSpot(ctx, input, on.spoken)
		return rec.Silent("tower_continuing_arrival_runway_still_held")
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeArrival})
	kind := continuing.Kind
	if kind == "" {
		kind = ClearanceLanding
	}
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: kind, Runway: on.spoken, Pavement: on.name,
		Phrase: contract.PhraseOf(landingWords(input.Flight.Callsign, on.spoken, m.wind(ctx, input), kind)),
	}
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// rollingOut is whether a landed arrival is still this position's runway's:
// on it, or not yet on it. Clear of a runway is having been on it and then
// off it. Into Burbank SWA2304 touched down 160 metres before runway 08 began,
// more than vacatedMeters from the pavement, and was sent to Ground at 130
// knots before it had reached the runway it then rolled down; Ground gave it
// a taxi from where it was, and it back-taxied the runway to get there. The
// aircraft is watched onto the pavement first, as a crossing is. One stopped
// off it is released all the same, so a runway is never held for an aircraft
// that will not reach it.
func rollingOut(rec *recorder, state State, ownship contract.AircraftState, meters float64) (string, bool) {
	if stoppedOffThePavement(ownship, meters) {
		return "", false
	}
	if !state.OnThePavement {
		if meters <= onTheRunwayMeters {
			rec.Add(eventRolledOut, struct{}{})
			return "tower_arrival_rolling_out", true
		}
		return "tower_arrival_not_yet_on_the_runway", true
	}
	if meters <= vacatedMeters {
		return "tower_arrival_still_on_the_runway", true
	}
	return "", false
}

// stoppedOffThePavement is an arrival that has turned off and stopped beside
// the runway, short of vacatedMeters. Into Miami AC21 rolled out on 09, turned
// off and stopped 73 metres from the centreline — off the pavement, and never
// the 150 metres that counts as properly clear — and Tower said nothing for a
// minute and a half until the pilot went to Ground on their own (T24). An
// aircraft stopped there is waiting to be told where to go, not still landing.
func stoppedOffThePavement(ownship contract.AircraftState, meters float64) bool {
	return ownship.OnGround && meters > onTheRunwayMeters && ownship.GroundspeedKts <= stoppedKts
}

// stoppedKts is slower than anything still rolling out or taxiing off.
const stoppedKts = 3

// seenGoingAround is an arrival this position was landing, or had told to
// continue, flying over its threshold too high to be landing: going around
// without a word. Tower sees that from the window, and an aircraft going
// around is told what to fly and who to talk to whether or not it called.
//
// An AI arrival with no landing clearance by two hundred feet goes around on
// its own and says nothing, and Tower, still holding it as continuing, cleared
// it to land as it climbed away and never handed it to Approach. It climbed on
// the runway heading waiting to be told something.
//
// The test is geometry because nothing else here is reliable: past the
// landing threshold, airborne, and more than goneAroundAboveFieldFt up. An
// aircraft landing crosses the threshold at fifty feet. A touch-and-go or the
// option climbs away past the threshold on purpose, so only a full stop or an
// arrival continuing for one is asked about.
func (m *Module) seenGoingAround(ctx context.Context, state State, input contract.Input) (contract.Outcome, bool, error) {
	runway, pavementName := "", ""
	switch {
	case state.HandedTo != "" || input.World.Ownship.OnGround:
		return contract.Outcome{}, false, nil
	case state.Continuing != nil && (state.Continuing.Kind == "" || state.Continuing.Kind == ClearanceLanding):
		runway, pavementName = state.Continuing.Runway, state.Continuing.Pavement
	case state.Clearance != nil && state.Clearance.Kind == ClearanceLanding:
		runway, pavementName = state.Clearance.Runway, state.Clearance.Pavement
	default:
		return contract.Outcome{}, false, nil
	}
	elevation, known := m.fieldElevation(ctx, input)
	if !known {
		return contract.Outcome{}, false, nil
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: pavementName}, runway, "")
	if !resolved {
		return contract.Outcome{}, false, nil
	}
	threshold, far, ends := thresholdAndEnd(on)
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !ends || !measurable || meters > goneAroundWithinMeters {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	height := ownship.AltitudeFtMSL - elevation
	thresholdPosition := threshold.Position()
	course := thresholdPosition.BearingTo(far.Position())
	if height <= goneAroundAboveFieldFt || alongFrom(threshold, course, ownship.Position()) <= 0 {
		return contract.Outcome{}, false, nil
	}
	rec := &recorder{}
	rec.Add(eventGoAroundSeen, goAroundSeen{Runway: runway, HeightFt: int(height)})
	if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: "went_around"})
	}
	var timers []contract.TimerChange
	if state.Clearance != nil {
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{ID: state.Clearance.ID, Reason: "went_around"})
		timers = append(timers, readbacks.Cancel(state.Clearance.ID))
	}
	if !input.OnFrequency() {
		out, err := rec.Silent("aircraft_not_addressable_on_tower_frequency", timers...)
		return out, true, err
	}
	out, err := m.missedApproach(ctx, rec, state, input, false, timers)
	return out, true, err
}

const (
	// goneAroundAboveFieldFt is how high over the threshold an arrival is
	// not landing. One landing crosses it at fifty feet.
	goneAroundAboveFieldFt = 300
	// goneAroundWithinMeters is how near the runway an aircraft is still
	// going around from it rather than somewhere else.
	goneAroundWithinMeters = 1852
)

// workTheHeldCrossing gives a crossing it refused the moment the runway is
// free.
//
// "Hold short, traffic on the runway" is a promise that the crossing is coming
// (FAA JO 7110.65 3-7-2), and the aircraft at the line waits for it rather
// than asking again. Into Toronto on 2 December ROU1962 asked to cross 24R
// three times between 12:07 and 12:08, was told to hold short each time, and
// then waited, as told: nothing here was watching for the runway to come
// free, and at 15:26 it was still at the line with EDV5187 and JZA837 behind
// it and nothing on 24R or its final. Every check is the one the pilot's own
// call gets, made silently, so a runway still busy says nothing.
func (m *Module) workTheHeldCrossing(ctx context.Context, input contract.Input, crossing Crossing) (contract.Outcome, error) {
	rec := &recorder{}
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	if !input.World.Ownship.OnGround {
		return rec.Silent("tower_held_crossing_not_on_the_ground")
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{}, crossing.Runway, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_held_short")
	}
	if meters, measurable := metersFromRunway(on.runway, input.World.Ownship); !measurable || meters > heldShortMeters {
		// Taxied away from the line: not waiting for this runway any more.
		return rec.Silent("tower_held_crossing_not_at_the_runway")
	}
	if _, refused := m.crossingRefusal(ctx, &recorder{}, input, surface, on); refused {
		return rec.Silent("tower_held_crossing_runway_busy")
	}
	return m.issueCrossing(rec, input, surface, on, crossing, "")
}
