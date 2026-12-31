package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// observe acts on a position report rather than on a radio call: it gives
// runways back, works the aircraft that are waiting for one, and watches
// arrivals. Giving a runway back is not a transmission, so it happens whether
// or not the pilot is still on this frequency.
func (m *Module) observe(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if departing(state) && state.HoldsPavement == "" && !input.World.Ownship.OnGround && state.HandedTo == "" {
		// Lined up or held short, and now flying: it left without its takeoff
		// clearance. It is still a departure, so it is sent on.
		return m.departed(ctx, &recorder{}, state, input)
	}
	if out, seen, err := m.seenGoingAround(ctx, state, input); seen || err != nil {
		return out, err
	}
	if held := state.HeldShort; held.cancelled() != nil && state.Clearance == nil && input.World.Ownship.OnGround {
		if out, decided, err := m.departureTakenBack(ctx, input, *held); decided || err != nil {
			return out, err
		}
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
	if owed := state.GaveWay.owed(); owed != nil && state.HoldsPavement == "" && state.Clearance == nil {
		return m.workTheOwedDeparture(ctx, state, input, *owed)
	}
	if crossing := state.Crossing; crossing.takenBack() &&
		state.HoldsPavement == "" && state.Clearance == nil && input.World.Ownship.OnGround {
		if out, decided, err := m.crossingTakenBack(ctx, state, input); decided || err != nil {
			return out, err
		}
	}
	// Refused, or lent here and already talking to this position: either way
	// the aircraft at the line is waiting for Tower. A record without Held has
	// only the contact to go on.
	if crossing := state.Crossing; crossing != nil && (crossing.Held || state.ContactEstablished) &&
		crossing.Issued == "" && state.HoldsPavement == "" && state.Clearance == nil {
		return m.workTheHeldCrossing(ctx, state, input)
	}
	if state.GoAroundIssued && state.HoldsPavement == "" && state.HandedTo == "" && input.World.Ownship.OnGround {
		return m.landedAfterGoAround(ctx, state, input)
	}
	if state.GoAroundIssued && !state.GoAroundAcknowledged && state.HandedTo == "" && !input.World.Ownship.OnGround {
		// Sent around and not answered. It is still the one going, so nobody is
		// sent around for it meanwhile.
		m.holdTheGoAround(ctx, input, state.WentAroundFrom)
	}
	if state.TurningOff != "" && state.HoldsPavement == "" && state.HandedTo == "" && input.World.Ownship.OnGround {
		return m.turnedOff(ctx, state, input)
	}
	if state.HoldsPavement == "" && groundCallOwed(state, input) {
		return repeatGroundCall(state, input)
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
	// Placed by the end this position cleared, not by the pavement key: at a
	// field with parallels "15/33" names two runways.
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
		if state.Crossing != nil {
			watchStopped(rec, input, *state.Crossing)
		}
		// Distance alone cannot tell an aircraft holding short from one that
		// has finished crossing, because a hold line can be inside
		// vacatedMeters. The aircraft must first be seen on the pavement.
		if meters <= onTheRunwayMeters {
			if state.Crossing == nil || state.Crossing.Started {
				return rec.Silent("tower_crossing_still_on_the_runway")
			}
			rec.Add(eventCrossingStarted, crossingStarted{Runway: saidRunway(state)})
			return rec.Silent("tower_crossing_under_way")
		}
		if state.Crossing != nil && !state.Crossing.Rounding && meters <= vacatedMeters &&
			pastTheEnd(on.runway, input.World.Ownship) {
			rec.Add(eventCrossingRounding, crossingRounding{Runway: saidRunway(state)})
			return rec.Silent("tower_crossing_going_round_the_end")
		}
		if state.Crossing != nil && !state.Crossing.Started && !leftTheLine(*state.Crossing, meters) &&
			!passedIt(surface, *state.Crossing, on.runway, input.World.Ownship, meters) {
			// Near the runway and never on it: waiting at the hold line.
			return m.crossingNotStarted(ctx, rec, input, surface, on, *state.Crossing)
		}
		crossing := Crossing{}
		if state.Crossing != nil {
			crossing = *state.Crossing
		}
		if !acrossAndClear(surface, crossing, on.runway, input.World.Ownship, meters) {
			return rec.Silent("tower_crossing_still_on_the_runway")
		}
		if state.Crossing != nil && state.Crossing.HoldShort != "" {
			// Across, and at the hold line of the runway it is departing from:
			// the pavement comes back and the aircraft stays.
			return m.keptToDepart(ctx, rec, state, input, *state.Crossing)
		}
		// Across. The pavement comes back, and the aircraft goes back to Ground
		// to finish its taxi.
		return m.released(ctx, rec, state, input, reasonCrossingComplete, contract.RoleGround)

	case purposeDeparture:
		if input.World.Ownship.OnGround {
			m.keepIntersections(ctx, input, surface, on, purposeDeparture)
			if standing := state.Clearance; standing != nil && standing.Kind == ClearanceTakeoff {
				if !standing.Heard {
					if out, decided, err := m.takeoffUnresolved(ctx, rec, state, input, surface, on, meters); decided || err != nil {
						return out, err
					}
				}
				if out, cancelled, err := m.clearedBehind(ctx, rec, input, surface, on, *standing); cancelled || err != nil {
					return out, err
				}
				if out, decided, err := m.notRolling(ctx, rec, state, input, surface, on, meters); decided || err != nil {
					return out, err
				}
			}
			m.spotUntilEntered(ctx, input, on, meters)
			return rec.Silent("tower_departure_still_on_the_ground")
		}
		// Airborne: the runway is free, and the aircraft goes to Departure.
		return m.released(ctx, rec, state, input, "departure_airborne", contract.RoleDeparture)

	case purposeArrival:
		if !input.World.Ownship.OnGround {
			noteOnFinal(rec, state, on, input)
			if standing, free := m.intersectionsToLand(ctx, input, surface, on); !free {
				if out, around, err := m.intersectionTaken(ctx, rec, state, input, on, standing); around || err != nil {
					return out, err
				}
			}
			out, err := m.watchApproach(ctx, rec, state, input, surface, on, meters)
			if err != nil || out.Transmission != nil {
				return out, err
			}
			if again, said, err := m.landingUnresolved(ctx, rec, state, input, surface, on); said || err != nil {
				return again, err
			}
			return out, nil
		}
		// Once it is on the ground, the next departure may line up behind it as
		// it rolls out.
		m.giveSpot(ctx, input, on.spoken)
		m.keepIntersections(ctx, input, surface, on, purposeArrival)
		if reason, rolling := m.rollingOut(ctx, rec, state, surface, on.runway, input.World.Ownship, meters); rolling {
			if out, said, err := m.holdBeside(rec, state, input, surface, on, meters); said || err != nil {
				return out, err
			}
			if state.OnThePavement && state.Beside == nil && m.clearOfIt(ctx, surface, on, input, ownMover(input)) &&
				m.give(ctx, input, state.HoldsPavement) {
				rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: reasonClearOfRunway})
				return rec.Silent(reasonNotPastTheLine)
			}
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
// Some crossings are never seen on the runway: the taxi goes round the end of
// it, or the only hold line is on the far side and the aircraft was across
// before it was cleared. Without this they would hold the runway until the hold
// expired. An aircraft waiting at its line stays where it is, and one still
// taxiing up to it is getting closer.
func leftTheLine(crossing Crossing, meters float64) bool {
	given := crossing.Issued != "" || crossing.Cancelled != nil
	return given && meters > heldShortMeters && meters > crossing.IssuedMeters+vacatedMeters
}

// released gives the pavement back and sends the aircraft to whoever has it
// next. The release does not depend on the handoff being heard, so an aircraft
// that has left this frequency still frees the runway.
func (m *Module) released(ctx context.Context, rec *recorder, state State, input contract.Input, reason string, next contract.Role) (contract.Outcome, error) {
	if next == contract.RoleDeparture {
		var initial initialHeading
		if state.Clearance != nil {
			initial = state.Clearance.Initial
		}
		m.takenOff(ctx, input, saidRunway(state), initial)
	}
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
// the runway, lined up on it, cleared off it, or holding it to leave. So is one whose
// last clearance was not played: it may be going on the one before.
func departing(state State) bool {
	if standing := state.Clearance; standing != nil &&
		(standing.Kind == ClearanceLineUp || standing.Kind == ClearanceTakeoff) {
		return true
	}
	if unheard := state.Unheard; unheard != nil && (unheard.Kind == ClearanceLineUp || unheard.Kind == ClearanceTakeoff) {
		return true
	}
	return state.HeldShort != nil || state.GaveWay.owed() != nil || state.HoldPurpose == purposeDeparture
}

// departed is a departure found in the air, whatever brought this position to
// look: the runway it holds goes back, and the aircraft goes to Departure (FAA
// JO 7110.65 3-9-9) rather than being read as an arrival.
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
	// The channel may be zero, and the position is then named alone. That still
	// tells the pilot they have been released.
	channel, _ := m.channelOf(ctx, input, contract.SectorQuery{Flight: input.Flight.ID, Facility: input.Station.Facility,
		Role: next, At: input.World.Ownship, Handoff: next == contract.RoleDeparture})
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
	rec.Add(eventHandedOff, handedOff{ID: input.TransmissionID(), At: input.Since(), To: next, FrequencyHz: channel, Words: said.Text, Said: said.Said})
	rec.coordinateAt(coordinationHandoff, next, station, runwayCoordination{
		Runway: saidRunway(state), Callsign: input.Flight.Callsign,
	})
	return rec.instruct(input, contract.CategoryInstruction, words, contract.ContactElements(string(next), channel, input.Station.FrequencyHz))
}

// watchApproach sends an arrival around when it is on short final to a runway
// that is not clear. It is deliberately narrow, because a spurious go-around is
// expensive: the aircraft must be within goAroundMeters and something else must
// be on the pavement.
func (m *Module) watchApproach(ctx context.Context, rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement, meters float64) (contract.Outcome, error) {
	if state.GoAroundIssued || meters > goAroundMeters {
		return rec.Silent("tower_arrival_still_inbound")
	}
	track, busy := m.landingTraffic(ctx, surface, on, input)
	if !busy || meters > m.goesAroundAt(ctx, surface, on, input, track) {
		return rec.Silent("tower_arrival_still_inbound")
	}
	if !input.OnFrequency() {
		// The aircraft is not listening here, so nothing said would reach it.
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
// anyway. Its runway went back when the go-around was issued, so the ordinary
// arrival watch does not cover it. It is watched off the runway it was sent
// around from, and then handed to Ground.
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
	if reason, rolling := m.rollingOut(ctx, rec, state, surface, on.runway, input.World.Ownship, meters); rolling {
		return rec.Silent(reason)
	}
	return m.handOn(ctx, rec, state, input, contract.RoleGround)
}

// saidRunway is the end this aircraft was given, rather than the name of the
// whole pavement the authority is held under.
func saidRunway(state State) string {
	// A crossing names the end Ground asked about, which is the name Ground
	// expects back.
	if state.Crossing != nil && state.Crossing.Runway != "" {
		return state.Crossing.Runway
	}
	if state.Clearance != nil && samePavement(state.Clearance.Pavement, state.HoldsPavement) {
		return state.Clearance.Runway
	}
	if state.HeldShort != nil && samePavement(state.HeldShort.Pavement, state.HoldsPavement) {
		return state.HeldShort.Runway
	}
	if state.HoldsPavement != "" {
		return state.HoldsPavement
	}
	// The pavement has already been given back, which is usual by the time a
	// pilot reports clear of it. The clearance still has the runway.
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

// handleTimer handles Tower's deadlines: a release not answered, an answer owed
// to a pilot, and a clearance not read back.
func (m *Module) handleTimer(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	switch input.Timer.Kind {
	case timerReleaseDue:
		// Silence is not a refusal: the departure goes.
		return m.releaseGiven(ctx, rec, state, input, input.Timer.ID, "unanswered")

	case timerAnswerDue:
		// Not a deadline about the pilot: this controller owes somebody an
		// answer, and the timer comes due immediately (timerAnswerDue).
		return m.answering(ctx, rec, state, stateVersion, input)

	case timerReadbackOverdue:
		if state.Clearance == nil || state.Clearance.ReadBack {
			return rec.Silent("tower_readback_already_complete")
		}
		if id := input.Timer.ID; strings.HasSuffix(id, ":readback") &&
			id != readbacks.Arm(state.Clearance.ID, input.Since()).ID {
			// A deadline for a clearance since replaced. The standing clearance
			// has a deadline of its own.
			return rec.Silent("tower_readback_timer_superseded")
		}
		// The cockpit has not reported the words played, and nobody can be late
		// reading back what they have not heard. The delivery result restarts
		// the clock with the full window. One that never comes is acted on by
		// the position reports (result_overdue.go), which say where the aircraft
		// is.
		if state.Clearance.resultOverdue(input.Since()) {
			return rec.Silent("tower_clearance_result_overdue")
		}
		if !state.Clearance.Heard {
			return rec.Silent("tower_clearance_not_yet_heard",
				readbacks.Arm(state.Clearance.ID, input.Since()))
		}
		// A transmission captured since this deadline was set is still being
		// transcribed or judged, so the pilot may already be answering. The
		// clock is restarted and nothing is said.
		if input.PilotIsAnswering(input.Timer.ArmedAtTurn) {
			return rec.Silent("tower_pilot_is_already_answering",
				readbacks.Arm(state.Clearance.ID, input.Since()))
		}
		if !input.OnFrequency() {
			return rec.Silent("aircraft_not_addressable_on_tower_frequency")
		}
		return remind(rec, state, input)

	default:
		return rec.Silent("tower_timer_not_recognised")
	}
}

// reasonCrossingComplete is the runway given back because the aircraft is
// across it.
const reasonCrossingComplete = "crossing_complete"

// waitingOnTheRunway is an aircraft lined up and waiting, watched until the
// runway is its to roll on. Tower gives the takeoff clearance without being
// asked, when the runway ahead is clear, nothing is on final, the spacing
// behind the departure ahead is enough, and the authority gives this aircraft
// the runway.
func (m *Module) waitingOnTheRunway(ctx context.Context, state State, input contract.Input, waiting Clearance) (contract.Outcome, error) {
	rec := &recorder{}
	if !waiting.Heard {
		surface, issue := m.field(ctx, input)
		on, resolved := runwayFor(surface, State{ExpectedRunway: waiting.Pavement}, waiting.Runway, "")
		if issue != "" || !resolved {
			return rec.Silent("tower_line_up_not_read_back")
		}
		return m.lineUpUnresolved(ctx, rec, state, input, surface, on)
	}
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	if !waiting.ReadBack && waiting.Overdue < maxReadbackReminders {
		// One clearance at a time. A line-up readback arriving after the
		// takeoff clearance would be checked against the takeoff and rejected.
		// A pilot who never reads it back is cleared once the time for two
		// reminders has gone, said or not: a busy channel does not hold the
		// runway for longer than a quiet one.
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
	if out, cancelled, err := m.clearedBehind(ctx, rec, input, surface, on, waiting); cancelled || err != nil {
		return out, err
	}
	if _, ahead := onTheWay(wayToTheLine(surface, on, input.World.Ownship), on, input); ahead {
		// Not on the runway yet, with somebody in front of it.
		return rec.Silent("tower_line_up_behind_another")
	}
	if _, busy := m.occupantAhead(ctx, on, input); busy {
		return rec.Silent("tower_line_up_runway_still_occupied")
	}
	if _, _, inbound := departureFinal(on, m.departingHere(ctx, surface, on, input)); inbound {
		return rec.Silent("tower_line_up_traffic_on_final")
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	if leader, behind := m.wakeAhead(ctx, input, on, initial); behind {
		m.keepNextTurn(ctx, input, surface, on, leader)
		return rec.Silent("tower_line_up_wake_turbulence")
	}
	if _, beside := m.arrivalBeside(ctx, input, surface, on, secondsToRoll(on, input.World.Ownship)); beside {
		return rec.Silent("tower_line_up_arrival_beside")
	}
	if _, unsure := m.notSeenLately(ctx, surface, on, input, purposeDeparture); unsure {
		return rec.Silent("tower_line_up_traffic_not_seen_lately")
	}
	if _, taken, reason := m.takeForDeparture(ctx, input, surface, on, initial); !taken {
		if reason == reasonDepartureAcross {
			return rec.Silent("tower_line_up_departure_across_its_course")
		}
		return rec.Silent("tower_line_up_runway_still_held")
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeDeparture})
	return m.clearForTakeoff(ctx, rec, state, input, on, initial)
}

// heldShortMeters is how far from the runway a departure can be and still be
// the one waiting at its hold line.
const heldShortMeters = 300

// workTheHeldDeparture is a departure this position held short, worked on every
// position report so the pilot does not have to call again. It is lined up
// behind a departure on its roll (FAA JO 7110.65 3-9-4), and cleared for
// takeoff when the runway is free, with the same checks as a takeoff clearance
// that was asked for.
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
	if meters, measurable := metersFromRunway(on.runway, input.World.Ownship); !measurable ||
		(meters > heldShortMeters && notAtTheLineYet(surface, on, input.World.Ownship)) {
		// Taxied away from the line, so it is not waiting for this runway.
		return rec.Silent("tower_held_departure_not_at_the_runway")
	}
	if stillOnItsWay(on, input.World.Ownship) {
		return rec.Silent("tower_held_departure_not_at_the_end_yet")
	}
	if cancelled := held.Cancelled; cancelled != nil && cancelled.Unresolved && !cancelled.Heard {
		if meters, _ := metersFromRunway(on.runway, input.World.Ownship); meters > onTheRunwayMeters {
			// Nothing it was told is known to have been heard, so the runway is
			// not kept for it again until something is.
			return rec.Silent("tower_held_departure_has_heard_nothing")
		}
	}
	if _, queued := aheadInLine(surface, on, input); queued {
		// Second at the line: the one ahead goes first.
		m.losePlace(ctx, input, held, on)
		return rec.Silent("tower_held_departure_behind_another")
	}
	if _, beside := besideItsWayStill(surface, on, &held, input); beside {
		m.losePlace(ctx, input, held, on)
		return rec.Silent("tower_held_departure_others_go_first")
	}
	if _, _, inbound := departureFinal(on, m.departingHere(ctx, surface, on, input)); inbound {
		m.losePlace(ctx, input, held, on)
		return rec.Silent("tower_held_departure_traffic_on_final")
	}
	if track, busy := m.occupant(ctx, on.runway, input); busy {
		if rolling(track) {
			return m.lineUp(ctx, rec, state, input, on, track.Callsign)
		}
		return rec.Silent("tower_held_departure_runway_occupied")
	}
	if _, unsure := m.notSeenLately(ctx, surface, on, input, purposeDeparture); unsure {
		return rec.Silent("tower_held_departure_traffic_not_seen_lately")
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	if leader, behind := m.wakeAhead(ctx, input, on, initial); behind {
		return m.lineUp(ctx, rec, state, input, on, leader.Callsign)
	}
	if arrival, beside := m.arrivalBeside(ctx, input, surface, on, secondsToRoll(on, input.World.Ownship)); beside {
		return m.lineUp(ctx, rec, state, input, on, arrival.Callsign)
	}
	if outcome, held, err := m.holdForCrossing(ctx, rec, state, input, on); held || err != nil {
		return outcome, err
	}
	if _, claimed := m.takeSpot(ctx, input, on.spoken); !claimed {
		// Somebody else is next: a departure lined up, or an arrival cleared.
		return m.lineUp(ctx, rec, state, input, on, "")
	}
	standing, taken, _ := m.takeForDeparture(ctx, input, surface, on, initial)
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

// workTheContinuingArrival clears an arrival that was told to continue as soon
// as its runway is free, and sends it around if it reaches short final with the
// runway still not. "Continue" tells the pilot the landing clearance is coming
// (FAA JO 7110.65 3-10-5), so they are not expected to ask again.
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
	noteOnFinal(rec, state, on, input)
	if track, none := m.noRoomToLand(ctx, state, input, surface, on); none {
		// Before the runway itself: one still occupied may be clear in time, and
		// the two arrivals are no farther apart for it.
		return m.sendAround(rec, input, continuing.Runway, track)
	}
	if track, busy := m.landingTraffic(ctx, surface, on, input); busy {
		meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
		if measurable && meters <= m.goesAroundAt(ctx, surface, on, input, track) {
			rec.Add(eventGoAroundIssued, goAroundIssued{
				Runway: continuing.Runway, Reason: "runway_occupied", Traffic: track.Callsign,
			})
			return rec.instruct(input, contract.CategorySafetyAlert,
				goAroundWords(input.Flight.Callsign, reasonTrafficOnRunway), goAround())
		}
		return rec.Silent("tower_continuing_arrival_runway_occupied")
	}
	if track, _, ahead := landingAhead(on, byNow(on, m.landingHere(ctx, surface, on, input))); ahead {
		// The arrival ahead has not landed yet.
		return m.uncleared(rec, state, input, on, blocked{
			silent: "tower_continuing_arrival_traffic_ahead", reason: "landing_traffic_ahead", traffic: track.Callsign,
			words: reasonTrafficLanding, passing: !m.landingAheadStays(ctx, state, input, on, track),
		})
	}
	if tooFarToLand(on, input.World.Ownship) {
		// Not near enough the runway to be cleared onto it yet.
		return rec.Silent("tower_continuing_arrival_still_far_out")
	}
	if m.crossingGoesFirst(ctx, state, input, on) {
		return rec.Silent("tower_continuing_arrival_crossing_goes_first")
	}
	if track, unsure := m.notSeenLately(ctx, surface, on, input, purposeArrival); unsure {
		// It may be on the runway and may not, so the pilot is told of no traffic.
		return m.uncleared(rec, state, input, on, blocked{
			silent: "tower_continuing_arrival_traffic_not_seen_lately", reason: reasonNotSeenLately,
			traffic: track.Callsign, passing: true,
		})
	}
	if standing, free := m.intersectionsToLand(ctx, input, surface, on); !free {
		if out, around, err := m.intersectionTaken(ctx, rec, state, input, on, standing); around || err != nil {
			return out, err
		}
		return rec.Silent("tower_continuing_arrival_crossing_runway_in_use")
	}
	if standing, claimed := m.claimSpot(ctx, input, on.spoken, purposeArrival, arrivalHold); !claimed {
		// A departure is lined up and waiting, and goes first.
		m.giveIntersections(ctx, input, surface, on)
		return m.uncleared(rec, state, input, on,
			keptFrom(input, on, standing, "tower_continuing_arrival_departure_lined_up", "line_up_spot_held"))
	}
	if standing, taken, reason := m.take(ctx, input, on, purposeArrival, arrivalHold); !taken {
		m.giveSpot(ctx, input, on.spoken)
		m.giveIntersections(ctx, input, surface, on)
		return m.uncleared(rec, state, input, on,
			keptFrom(input, on, standing, "tower_continuing_arrival_runway_still_held", reason))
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
	return rec.giveClearance(input, clearance)
}

// rollingOut is whether a landed arrival still needs this position's runway: it
// is on it, or has not reached it yet. An aircraft can touch down before the
// runway begins, farther than vacatedMeters from it, so it must be seen on the
// pavement before being away from it means it has vacated. One stopped off the
// pavement is released all the same, so a runway is never held for an aircraft
// that will not reach it.
//
// All of it past the hold line is clear of the runway, however near the line is. One
// still to read back a hold short of the next runway is kept until vacatedMeters.
func (m *Module) rollingOut(ctx context.Context, rec *recorder, state State, surface contract.Surface, runway contract.Runway, ownship contract.AircraftState, meters float64) (string, bool) {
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
	owes := state.Beside != nil && !state.Beside.ReadBack
	if meters <= vacatedMeters && (owes || !m.wholePastTheLine(ctx, surface, runway, ownship, meters)) {
		return "tower_arrival_still_on_the_runway", true
	}
	return "", false
}

// stoppedOffThePavement is an arrival that has turned off and stopped beside
// the runway, short of vacatedMeters. It is waiting to be told where to go.
func stoppedOffThePavement(ownship contract.AircraftState, meters float64) bool {
	return ownship.OnGround && meters > onTheRunwayMeters && ownship.GroundspeedKts <= stoppedKts
}

// stoppedKts is slower than anything still rolling out or taxiing off.
const stoppedKts = 3

// workTheHeldCrossing gives a crossing it refused as soon as the runway is
// free. "Hold short, traffic on the runway" tells the pilot the crossing is
// coming (FAA JO 7110.65 3-7-2), so they wait rather than ask again. The checks
// are the ones the pilot's own call gets, and a runway still busy says nothing.
func (m *Module) workTheHeldCrossing(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	return m.giveTheHeldCrossing(ctx, &recorder{}, state, input)
}

// giveTheHeldCrossing is workTheHeldCrossing for a turn that has already recorded
// something.
func (m *Module) giveTheHeldCrossing(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	crossing := *state.Crossing
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}
	if !input.World.Ownship.OnGround {
		return rec.Silent("tower_held_crossing_not_on_the_ground")
	}
	if cancelled := crossing.Cancelled; cancelled != nil {
		if !cancelled.NeverCleared && input.Since().Before(cancelled.ClearAgainAt) {
			return rec.Silent("tower_cancelled_crossing_did_not_go")
		}
		if len(cancelled.Awaiting) > 0 && input.Since().Before(cancelled.SayAgainAt) {
			// Still to be said or on its way: one thing at a time.
			return rec.Silent("tower_crossing_cancellation_still_awaited")
		}
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{}, crossing.Runway, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_held_short")
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if measurable && wentUncleared(crossing, on.runway, input.World.Ownship, meters) {
		crossing.IssuedSide = sideOf(on.runway, crossing.HeldAt.point())
		state.Crossing = &crossing
		return m.followAcross(ctx, rec, state, input, surface, on, meters)
	}
	// Past the end of the runway the line itself can be farther out than that, and the
	// line to it farther still.
	_, atLine := entryOf(surface, on, input.World.Ownship.Position())
	if !measurable || (meters > heldShortMeters && !atLine && !waitsWhereTold(crossing, input.World.Ownship)) {
		// Taxied away from the line, so it is not waiting for this runway.
		return rec.Silent("tower_held_crossing_not_at_the_runway")
	}
	if refusal, refused := m.crossingRefusal(ctx, &recorder{}, input, surface, on, crossing); refused {
		m.waitForATurn(ctx, rec, input, surface, on, crossing, refusal)
		m.workTheWay(rec, input, on, crossing, refusal)
		m.noteReadyToCross(ctx, input, on, crossing, refusal)
		return rec.Silent("tower_held_crossing_" + refusal.reason)
	}
	return m.issueCrossing(rec, input, surface, on, crossing, "")
}
