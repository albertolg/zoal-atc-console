package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// arrival is an aircraft reporting itself inbound.
//
// The same two questions decide it, and the answer when the runway is not
// available is "continue": an arrival that cannot be cleared is not refused,
// it is told to keep coming while somebody else finishes with the pavement.
func (m *Module) arrival(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if departing(state) && !input.World.Ownship.OnGround {
		// Airborne off this position's own runway. In the convoy replay AC23,
		// lined up behind a heavy, left without its takeoff clearance and said
		// "128.175 AC23" at 642 feet; read as a call, it was told "cleared to
		// land" and the runway was taken for an arrival nobody was making.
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
	kind := arrivalKind(judged.Slot("request"), m.standard(ctx, input))
	if standing := state.Clearance; standing != nil && standing.Kind == kind &&
		samePavement(standing.Pavement, on.name) {
		return rec.instruct(input, contract.CategoryClearance, standing.Words(), standing.elements(),
			readbacks.Arm(standing.ID, input.Since()))
	}

	if _, meters, ahead := landingAhead(on, input); ahead && !input.World.Ownship.OnGround {
		// Number two behind an arrival still in the air: continue, and the
		// landing clearance follows once it has landed and vacated (T35).
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "landing_traffic_ahead"})
		rec.Add(eventArrivalContinuing, arrivalContinuing{Continuing: Continuing{
			Runway: on.spoken, Pavement: on.name, Kind: kind,
		}})
		return rec.speak(input, contract.CategoryInstruction,
			continueWords(callsign, on.spoken, finalWords(meters)))
	}
	if tooFarToLand(on, input.World.Ownship) {
		// Nine miles out and on no final, SKW3911 was cleared to land and
		// given the runway (T47). Continue; the clearance follows inside
		// landingClearanceMeters, unasked, as it does behind traffic.
		rec.Add(eventArrivalContinuing, arrivalContinuing{Continuing: Continuing{
			Runway: on.spoken, Pavement: on.name, Kind: kind,
		}})
		return rec.speak(input, contract.CategoryInstruction, continueWords(callsign, on.spoken, nil))
	}
	if outcome, refused, err := m.refuse(ctx, rec, input, on, purposeArrival, arrivalHold,
		func(reason contract.Words) contract.Words {
			// Owed: the landing clearance follows the moment the runway is
			// free, without the pilot asking again (T28).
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
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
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
			// authorizes no more than it is the touch and go (NAT-T2).
			return ClearanceTouchAndGo
		}
		return ClearanceOption
	case "touch_and_go":
		return ClearanceTouchAndGo
	default:
		return ClearanceLanding
	}
}

// vacated is the pilot reporting they are off the runway. It is the report that
// gives the pavement back, so it is the one Tower acts on fastest. More is a
// report with a request behind it.
func (m *Module) vacated(ctx context.Context, rec *recorder, state State, input contract.Input, more bool) (contract.Outcome, error) {
	callsign := input.Flight.Callsign

	// Give the pavement back, where this position still has it. That is a
	// different question from where the pilot goes next, and tying the two
	// together is what left a live flight sitting on a taxiway at Toronto.
	//
	// The runway had already been released: the aircraft rolled out while it
	// was off this frequency, and a release is not a transmission, so observe
	// gave the pavement back in silence. That silence took HoldsPavement with
	// it, and when the pilot came back and said they were clear of the runway
	// this answered "roger" and stopped — the one word that tells a pilot
	// nothing and leaves them nowhere.
	if state.HoldsPavement != "" {
		if m.give(ctx, input, state.HoldsPavement) {
			rec.Add(eventRunwayReleased, runwayReleased{
				Pavement: state.HoldsPavement, Reason: "pilot_reported_clear",
			})
		}
	}

	if !workedThisArrival(state) {
		// Not an aircraft this position put on the runway. Saying "contact
		// Ground" to somebody Tower never cleared would be sending a stranger
		// somewhere on their own say-so.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}

	// The frequency where the field publishes exactly one, and the position's
	// name alone where it publishes several. Toronto has three Ground positions
	// — south, north and centre — and naming the wrong one of them is worse
	// than naming none; saying nothing at all is worse than both, because a
	// pilot told "contact Ground" looks the number up and a pilot told "roger"
	// does not know they have been released.
	channel, _ := m.channelFor(ctx, input, contract.RoleGround)
	rec.Add(eventHandedOff, handedOff{To: contract.RoleGround, FrequencyHz: channel})
	rec.coordinateAt(coordinationHandoff, contract.RoleGround, contract.StationOn(ctx, m.stations, input.Station.Facility, contract.RoleGround, channel), runwayCoordination{
		Runway: saidRunway(state), Callsign: callsign,
	})
	if more && channel != 0 && channel == input.Station.FrequencyHz {
		// Ground is on this channel and has been asked already. "Remain this
		// frequency" would have the pilot ask again.
		rec.callForGround(input)
		return rec.Silent("tower_call_given_to_ground")
	}
	return rec.instruct(input, contract.CategoryInstruction, handOnWords(callsign, line("position_ground"), channel, input.Station.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements(string(contract.RoleGround), channel, input.Station.FrequencyHz))
}

// workedThisArrival reports that this position is the one that brought the
// aircraft in, which is what makes a report of being clear of the runway this
// controller's to answer.
//
// Either it still holds the pavement, or it has a landing clearance standing
// for the aircraft. The second is the case that matters: the runway is given
// back the moment the aeroplane is off it, which is usually before the pilot
// gets round to saying so.
func workedThisArrival(state State) bool {
	if state.HoldsPavement != "" {
		return true
	}
	if state.GoAroundIssued && state.HandedTo == "" {
		// Sent around, and landed anyway. Into Chengdu the pilot touched
		// down on 20L after the go-around, reported clear and asked for
		// Ground, and was answered "roger" and then "stand by" (T37). The
		// aircraft is on this position's runway because this position cleared
		// it there; whether it should have landed is a conversation for later,
		// and getting it off the frequency and to Ground is not.
		return true
	}
	return state.Clearance != nil && state.Clearance.Kind.Arrival()
}

// goingAround is the pilot deciding not to land. The runway they were cleared
// onto is theirs no longer, and Tower says as little as possible while they fly
// the aeroplane.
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
	return m.missedApproach(ctx, rec, state, input, true, timers)
}

// missedApproach is what an arrival going around flies and who it goes to.
//
// Into Chicago a go-around here was answered "roger", which tells the pilot
// nothing about where to go or who to talk to (T30). An instrument approach
// clearance already authorises its published missed approach (FAA JO 7110.65
// 4-8-9), so that is what an aircraft that flew one is told to fly; one on a
// visual approach has no published missed approach and is kept on the runway
// heading, unless the ground ahead does not allow it and the runway has an
// instrument approach whose missed approach it can be sent round instead
// (T57). Then it goes back to Approach, which sequences it for another
// approach — Approach is told by the handoff that the arrival did not land.
// A field with no Approach keeps the aircraft here.
//
// roger is whether the pilot said they were going around. One seen doing it
// without a word is told the same, without a "roger" for a call nobody made.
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
	channel, _ := m.channelFor(ctx, input, contract.RoleApproach)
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
// clears it to land: six miles. A landing clearance is for an aircraft about
// to use the runway, and it holds the runway against every departure until it
// does. Into Santa Ana on 28 November SKW3911 called inbound nine miles west of
// the field, heading 061 and on no final, and was cleared to land and given
// the runway on the spot (T47). Farther out than this the arrival is told to
// continue, and the clearance follows when it is close enough. Five-mile
// finals are cleared on the call, as they always were.
const landingClearanceMeters = 6 * 1852.0

// tooFarToLand is an airborne arrival farther from the runway than
// landingClearanceMeters. An aircraft whose position cannot be measured is not
// held off: the clearance it would have had before is no worse than none.
func tooFarToLand(on pavement, ownship contract.AircraftState) bool {
	if ownship.OnGround {
		return false
	}
	meters, measurable := metersFromRunway(on.runway, ownship)
	return measurable && meters > landingClearanceMeters
}
