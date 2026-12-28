package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// An aircraft in distress has the right of way over all other traffic (FAA JO
// 7110.65 2-1-4), and at a tower that means the runway.
//
// When a mayday on final is refused the runway, this position sends itself a
// coordination about the flight in the way, and that flight's own activation
// gives the runway up. A departure not yet rolling has its clearance cancelled
// and leaves the runway or holds where it is. One already rolling goes, because
// stopping it at speed is the greater danger. An arrival ahead keeps landing,
// because it will be off the runway sooner than it could be sent around and
// sequenced again. The aircraft in distress is told to continue, and its
// landing clearance follows as soon as the runway is free.

// coordinationEmergencyTraffic is this position telling itself, about an
// aircraft holding the runway, that an aircraft in distress needs it.
const coordinationEmergencyTraffic = "tower.emergency_traffic"

// GaveWay is what this aircraft was told to make room for an aircraft in
// distress, and whether it has said it back.
type GaveWay struct {
	Phrase   contract.Phrase `json:"phrase"`
	ReadBack bool            `json:"readBack,omitempty"`
	// Owed is the departure told to hold where it was, which is worked again without a
	// call once the aircraft in distress is done with the runway (after_distress.go).
	Owed *OwedDeparture `json:"owed,omitempty"`
}

// onRunwayMeters is how near a runway's centreline an aircraft is on it.
const onRunwayMeters = 40

// makeRoom asks for the runway an aircraft in distress was refused, from the
// aircraft holding it. Only distress has priority, and only another aircraft
// can be asked.
func (m *Module) makeRoom(rec *recorder, input contract.Input, declared Emergency) {
	if !declared.Distress || rec.blocker == "" || rec.blocker == input.Flight.ID {
		return
	}
	rec.Tell(contract.CoordinationEffect{
		Kind: coordinationEmergencyTraffic, From: contract.RoleTower, To: contract.RoleTower,
		FlightID: rec.blocker,
	}, runwayCoordination{Runway: rec.blockedOn, Callsign: input.Flight.Callsign, Distress: input.Flight.ID})
}

// emergencyTraffic is the aircraft holding the runway hearing that an aircraft
// in distress needs it.
func (m *Module) emergencyTraffic(ctx context.Context, rec *recorder, state State, input contract.Input, event contract.CoordinationEvent) (contract.Outcome, error) {
	wanted, ok := coordinatedRunway(event)
	if !ok || state.Emergency != nil {
		return rec.Silent("tower_emergency_traffic_not_ours_to_give")
	}
	ownship := input.World.Ownship
	if !ownship.OnGround {
		// An arrival ahead lands, and a departure already airborne is going.
		return rec.Silent("tower_emergency_traffic_airborne")
	}
	clearance := state.Clearance
	takeoff := clearance != nil && clearance.Kind == ClearanceTakeoff
	departing := takeoff || (clearance != nil && clearance.Kind == ClearanceLineUp)
	holds := state.HoldsPavement != "" && samePavement(state.HoldsPavement, wanted)
	if !holds && !(departing && samePavement(clearance.Pavement, wanted)) {
		return rec.Silent("tower_emergency_traffic_not_holding_it")
	}
	if takeoff && ownship.GroundspeedKts >= rollingKts {
		return rec.Silent("tower_emergency_traffic_departure_rolling")
	}
	if !input.OnFrequency() {
		// Nothing said reaches them, and a runway given back with the
		// aircraft still on it would be cleared to somebody else.
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	}

	var timers []contract.TimerChange
	runway := saidRunway(state)
	if clearance != nil {
		runway = clearance.Runway
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{ID: clearance.ID, Reason: "emergency_traffic"})
		timers = append(timers, readbacks.Cancel(clearance.ID))
		if clearance.Kind == ClearanceLineUp {
			m.giveSpot(ctx, input, clearance.Runway)
		}
	}
	if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: "emergency_traffic"})
	}

	callsign := input.Flight.Callsign
	var owed *OwedDeparture
	if takeoff {
		owed = owedAfterDistress(event, *clearance, input.Since())
	}
	words := holdForEmergencyWords(callsign, takeoff)
	elements := []contract.Element{contract.Actionless(contract.ElementHoldPosition)}
	if m.onTheRunway(ctx, input, wanted, clearance) {
		// Off the runway it is somewhere else, and asks again from there.
		owed = nil
		words = exitForEmergencyWords(callsign, runway, takeoff)
		elements = []contract.Element{contract.OnRunway(contract.ElementVacate, runway)}
	}
	rec.Add(eventGaveWay, GaveWay{Phrase: contract.PhraseOf(words), Owed: owed})
	return rec.instruct(input, contract.CategorySafetyAlert, words, elements, timers...)
}

// gaveWayReadback checks the readback of the instruction that made room. A
// correct one is answered with silence, a wrong one with the instruction
// again, and one the check could not verify with "say again".
func (m *Module) gaveWayReadback(ctx context.Context, rec *recorder, gave GaveWay, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: gave.Phrase.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventGaveWayReadBack, struct{}{})
		return rec.Silent("tower_gave_way_read_back")
	case readback.Incorrect:
		return rec.speak(input, contract.CategorySafetyAlert, gave.Phrase.Words())
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
}

// onTheRunway reports that the aircraft is on the pavement rather than short of
// it. An aircraft lined up and waiting is on it by its clearance; anything else
// is measured, and one this position cannot place is taken to be on it, so it
// is told to leave rather than to stay.
func (m *Module) onTheRunway(ctx context.Context, input contract.Input, wanted string, clearance *Clearance) bool {
	if clearance != nil && clearance.Kind == ClearanceLineUp {
		return true
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return true
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: wanted}, "", "")
	if !resolved {
		return true
	}
	meters, measured := metersFromRunway(on.runway, input.World.Ownship)
	return !measured || meters <= onRunwayMeters
}

func exitForEmergencyWords(callsign, runway string, cancel bool) contract.Words {
	if cancel {
		return address(callsign, line("cancel_takeoff_exit_emergency", "runway", spokenRunway(runway)))
	}
	return address(callsign, line("exit_runway_emergency", "runway", spokenRunway(runway)))
}

func holdForEmergencyWords(callsign string, cancel bool) contract.Words {
	if cancel {
		return address(callsign, line("cancel_takeoff_hold_emergency"))
	}
	return address(callsign, line("hold_position_emergency"))
}
