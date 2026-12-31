package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// arrival is an aircraft reporting itself inbound. When the runway is not
// available the answer is "continue": the arrival is not refused, and the
// landing clearance follows once the runway is free.
func (m *Module) arrival(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if departing(state) && !input.World.Ownship.OnGround {
		// Airborne off this position's own runway. A departure's first call can
		// be read as an inbound report, and must not be answered with a landing
		// clearance.
		return m.departed(ctx, rec, state, input)
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.noField(input, issue)
	}
	on, resolved := runwayFor(surface, state, judged.Slot("runway"), m.inUseFor(ctx, input, false))
	if !resolved {
		return rec.speak(input, contract.CategoryAdvisory, sayRunwayWords(callsign))
	}
	if state.OnFinal != "" && !onTheFinal(on, input.World.Ownship) {
		// Calling from somewhere else: the final it was seen on was another
		// approach, a circuit ago.
		rec.Add(eventArrivalOnFinal, arrivalOnFinal{})
	}
	noteOnFinal(rec, state, on, input)
	kind := arrivalKind(judged.Slot("request"), m.standard(ctx, input))
	if standing := state.Clearance; standing != nil && standing.Kind == kind &&
		samePavement(standing.Pavement, on.name) {
		return rec.repeatClearance(input, *standing)
	}

	if track, none := m.noRoomToLand(ctx, state, input, surface, on); none {
		return m.sendAround(rec, input, on.spoken, track)
	}
	if _, meters, ahead := landingAhead(on, byNow(on, m.landingHere(ctx, surface, on, input))); ahead && !input.World.Ownship.OnGround {
		// Number two behind an arrival still in the air: continue, and the
		// landing clearance follows once the one ahead has landed and vacated.
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "landing_traffic_ahead"})
		rec.Add(eventArrivalContinuing, arrivalContinuing{Continuing: Continuing{
			Runway: on.spoken, Pavement: on.name, Kind: kind,
		}})
		return rec.speak(input, contract.CategoryInstruction,
			continueWords(callsign, on.spoken, finalWords(meters)))
	}
	if tooFarToLand(on, input.World.Ownship) || m.crossingGoesFirst(ctx, state, input, on) {
		// Continue. The clearance follows nearer the runway without the pilot asking
		// again.
		rec.Add(eventArrivalContinuing, arrivalContinuing{Continuing: Continuing{
			Runway: on.spoken, Pavement: on.name, Kind: kind,
		}})
		return rec.speak(input, contract.CategoryInstruction, continueWords(callsign, on.spoken, nil))
	}
	if outcome, refused, err := m.refuse(ctx, rec, input, surface, on, purposeArrival, arrivalHold,
		func(reason contract.Words) contract.Words {
			// Recorded as owed, so the landing clearance follows when the
			// runway is free without the pilot asking again.
			rec.Add(eventArrivalContinuing, arrivalContinuing{Continuing: Continuing{
				Runway: on.spoken, Pavement: on.name, Kind: kind,
			}})
			return continueWords(callsign, on.spoken, reason)
		}); refused || err != nil {
		return outcome, err
	}

	clearance := Clearance{
		ID: input.TransmissionID(), Kind: kind,
		Runway: on.spoken, Pavement: on.name,
		Phrase: contract.PhraseOf(landingWords(callsign, on.spoken, m.wind(ctx, input), kind)),
	}
	return rec.giveClearance(input, clearance)
}

// arrivalKind is what the pilot asked to do with the runway. A pilot who asked
// for nothing in particular is landing.
func arrivalKind(request string, standard contract.Standard) ClearanceKind {
	switch request {
	case "option":
		if standard.ICAOFamily() {
			// The option is the FAA's (7110.65 3-8-1): a full stop, a touch and
			// go, a stop and go or a low approach at the pilot's choice. ICAO
			// and the UK have no such clearance, and the nearest one that
			// authorizes no more than it is the touch and go.
			return ClearanceTouchAndGo
		}
		return ClearanceOption
	case "touch_and_go":
		return ClearanceTouchAndGo
	default:
		return ClearanceLanding
	}
}

// vacated is the pilot reporting they are off the runway, which gives the
// pavement back. More is a report with a request behind it.
func (m *Module) vacated(ctx context.Context, rec *recorder, state State, input contract.Input, more bool) (contract.Outcome, error) {
	callsign := input.Flight.Callsign

	// Giving the pavement back is separate from sending the pilot on. The
	// runway may already have been released on observation, without a
	// transmission, and the pilot still has to be told who to contact.
	if state.HoldsPavement != "" {
		if m.give(ctx, input, state.HoldsPavement) {
			rec.Add(eventRunwayReleased, runwayReleased{
				Pavement: state.HoldsPavement, Reason: "pilot_reported_clear",
			})
		}
	}

	if !workedThisArrival(state) {
		// This position did not put the aircraft on the runway, so it has no
		// business sending it to Ground.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}

	// The channel may be zero, and the hand-on then names the position alone.
	// Even that is better than "roger", which does not tell the pilot they have
	// been released.
	channel, _ := m.channelFor(ctx, input, contract.RoleGround)
	silent := more && channel != 0 && channel == input.Station.FrequencyHz
	words := handOnWords(callsign, line("position_ground"), channel, input.Station.FrequencyHz, m.standard(ctx, input))
	handed := handedOff{To: contract.RoleGround, FrequencyHz: channel}
	if !silent {
		said := contract.PhraseOf(words)
		handed.ID, handed.At, handed.Words, handed.Said = input.TransmissionID(), input.Since(), said.Text, said.Said
	}
	rec.Add(eventHandedOff, handed)
	rec.coordinateAt(coordinationHandoff, contract.RoleGround, contract.StationOn(ctx, m.stations, input.Station.Facility, contract.RoleGround, channel), runwayCoordination{
		Runway: saidRunway(state), Callsign: callsign,
	})
	if silent {
		// Ground is on this channel and is given the request directly. "Remain
		// this frequency" would have the pilot ask again.
		rec.callForGround(input)
		return rec.Silent("tower_call_given_to_ground")
	}
	return rec.instruct(input, contract.CategoryInstruction, words,
		contract.ContactElements(string(contract.RoleGround), channel, input.Station.FrequencyHz))
}

// workedThisArrival reports that this position brought the aircraft in, which
// makes a report of being clear of the runway this controller's to answer.
// Either it still holds the pavement, or a landing clearance stands: the runway
// is usually given back on observation before the pilot reports clear.
func workedThisArrival(state State) bool {
	if state.HoldsPavement != "" {
		return true
	}
	if state.GoAroundIssued && state.HandedTo == "" {
		// Sent around, and landed anyway. The aircraft is on this position's
		// runway, so this position still sends it to Ground.
		return true
	}
	return state.Clearance != nil && state.Clearance.Kind.Arrival()
}

// goingAround is the pilot deciding not to land. The runway they were cleared
// onto is released, their clearance is withdrawn, and an airborne aircraft is
// given its missed approach.
func (m *Module) goingAround(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: "pilot_went_around"})
	}
	if state.GoAroundIssued && !state.GoAroundAcknowledged {
		rec.Add(eventGoAroundAcknowledged, struct{}{})
	}
	var timers []contract.TimerChange
	if state.Clearance != nil {
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{ID: state.Clearance.ID, Reason: "pilot_went_around"})
		timers = append(timers, readbacks.Cancel(state.Clearance.ID))
	}
	if input.World.Ownship.OnGround {
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(input.Flight.Callsign), timers...)
	}
	if state.Continuing != nil {
		// Told to continue, it is owed a landing clearance no longer.
		rec.Add(eventGoAroundSeen, goAroundSeen{Runway: state.Continuing.Runway})
	}
	return m.missedApproach(ctx, rec, state, input, true, timers)
}

// missedApproach is what an arrival going around flies and who it goes to.
//
// An instrument approach clearance already authorises its published missed
// approach (FAA JO 7110.65 4-8-9), so an aircraft that flew one is told to fly
// it. A visual approach has no published missed approach, so that aircraft is
// kept on the runway heading, unless the ground ahead does not allow it and the
// runway has an instrument approach whose missed approach it can fly instead.
// It then goes back to Approach, which learns from the handoff that the arrival
// did not land. A field with no Approach keeps the aircraft here.
//
// roger is whether the pilot said they were going around. One seen doing it
// without a word is told the same, without the "roger".
func (m *Module) missedApproach(ctx context.Context, rec *recorder, state State, input contract.Input, roger bool, timers []contract.TimerChange) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	fly := line("fly_missed_approach")
	if state.ExpectedApproach == "" || strings.EqualFold(state.ExpectedApproach, "visual") {
		if m.runwayHeadingClears(ctx, state, input) {
			fly = line("fly_runway_heading")
		}
	}
	flyKey, contactKey := "fly", "fly_contact"
	if roger {
		flyKey, contactKey = "roger_fly", "roger_fly_contact"
	}
	channel, _ := m.channelOf(ctx, input, contract.SectorQuery{Flight: input.Flight.ID, Facility: input.Station.Facility,
		Role: contract.RoleApproach, At: input.World.Ownship, GoAround: true})
	if channel == 0 {
		return rec.instruct(input, contract.CategoryInstruction, address(callsign, line(flyKey, "instruction", fly)), goAround(), timers...)
	}
	words := address(callsign, line(contactKey, "instruction", fly,
		"position", line("position_approach"), "frequency", frequency(channel, m.standard(ctx, input))))
	said := contract.PhraseOf(words)
	rec.Add(eventHandedOff, handedOff{To: contract.RoleApproach, FrequencyHz: channel, Words: said.Text, Said: said.Said})
	rec.coordinate(coordinationHandoff, contract.RoleApproach, runwayCoordination{
		Runway: saidRunway(state), Callsign: callsign, Purpose: handoffForMissedApproach,
	})
	return rec.instruct(input, contract.CategoryInstruction, words,
		append(goAround(), contract.ContactElements(string(contract.RoleApproach), channel, 0)...), timers...)
}

// landingClearanceMeters is how near the runway an arrival is before Tower
// clears it to land: six miles. A landing clearance holds the runway against
// every departure until the aircraft has used it, so an arrival farther out is
// told to continue and is cleared when it is close enough. Six miles leaves
// room for the usual five-mile final to be cleared on the call.
const landingClearanceMeters = 6 * 1852.0

// tooFarToLand is an airborne arrival farther from the runway than
// landingClearanceMeters. An aircraft whose position cannot be measured is not
// held off.
func tooFarToLand(on pavement, ownship contract.AircraftState) bool {
	if ownship.OnGround {
		return false
	}
	meters, measurable := metersFromRunway(on.runway, ownship)
	return measurable && meters > landingClearanceMeters
}
