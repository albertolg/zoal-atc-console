package departure

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// climb is a pilot asking for an altitude.
//
// A controller may not climb an aircraft into airspace it does not own, so the
// published boundary at the requested altitude decides this and not the number.
func (m *Module) climb(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	requested, given := requestedAltitude(judged.Slot("altitude_ft"))
	if !given {
		return rec.speak(input, contract.CategoryAdvisory, sayAltitudeWords(callsign))
	}
	if requested != state.RequestedAltitudeFt {
		rec.Add(eventAltitudeRequested, altitudeRequested{AltitudeFt: requested})
	}
	if standing := state.Climb; standing != nil && standing.AltitudeFt == requested {
		// Already assigned: the same climb is said again.
		return rec.instruct(input, contract.CategoryInstruction, standing.Words(),
			[]contract.Element{m.levelElement(ctx, input, standing.AltitudeFt)}, readbacks.Arm(standing.ID, input.Since()))
	}

	if next, mine := m.beyondMyAirspace(ctx, input, requested); mine {
		return m.climbTowardOthers(ctx, rec, state, input, requested, next)
	}

	lowest := m.lowestLevel(ctx, state, input)
	if m.aboveSea(ctx, input, requested) < lowest {
		// Under the ground ahead (terrain.go).
		rec.Add(eventClimbRefused, climbRefused{AltitudeFt: requested, Reason: "below_terrain_minimum"})
		return rec.speak(input, contract.CategoryAdvisory, m.unableTerrainWords(ctx, input, requested))
	}
	// Separated from every other aircraft, or not given (FAA JO 7110.65 5-5-4,
	// 4-5-1).
	if level, exact := m.clearLevel(ctx, input, requested, lowest); !exact {
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: requested})
		text := m.unableTrafficWords(ctx, input, requested, level)
		if level == 0 {
			return rec.speak(input, contract.CategoryAdvisory, text)
		}
		return m.issueLevel(ctx, rec, input, level, text)
	}

	field, _ := m.field(ctx, input)
	climb := Climb{
		ID: input.TransmissionID(), AltitudeFt: requested, Issued: input.Since(),
		Phrase: contract.PhraseOf(climbWords(callsign, requested, field)),
	}
	rec.Add(eventClimbIssued, climbIssued{Climb: climb})
	return rec.instruct(input, contract.CategoryInstruction, climb.Words(),
		[]contract.Element{m.levelElement(ctx, input, requested)}, readbacks.Arm(climb.ID, input.Since()))
}

// climbTowardOthers answers a request for a level in somebody else's airspace
// with as much of it as this position owns.
//
// It climbs the aircraft to the top of this position's airspace and says who
// gives the rest, as check-in does with a strip's cruise. topOfClimb then hands
// the aircraft on, with the next frequency, once it gets there.
//
// It refuses outright only where there is nothing to give: no level of its own
// above the aircraft, or a level already held at or above that ceiling, which
// this position does not take away.
func (m *Module) climbTowardOthers(ctx context.Context, rec *recorder, state State, input contract.Input, requested int, next string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	refuse := func() (contract.Outcome, error) {
		rec.Add(eventClimbRefused, climbRefused{
			AltitudeFt: requested, Reason: "outside_this_airspace",
		})
		return rec.speak(input, contract.CategoryAdvisory, unableClimbWords(callsign, next))
	}
	ceiling := m.assignableCeiling(ctx, input, requested)
	if ceiling <= 0 || assignedAltitude(state) >= ceiling {
		return refuse()
	}
	// A climb above what it already has, so terrain does not limit it
	// (terrain.go).
	level, exact := m.clearLevel(ctx, input, ceiling, 0)
	if !exact {
		if level <= 0 || assignedAltitude(state) >= level {
			return refuse()
		}
		// Part way, with the rest of this position's own airspace owed, as at
		// check-in.
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: ceiling})
	} else {
		level = ceiling
	}
	field, _ := m.field(ctx, input)
	return m.issueLevel(ctx, rec, input, level, climbExpectWords(callsign, level, field, next))
}

// initialLevelHeld reports a strip whose level is the initial one Delivery
// cleared, below a cruise it carries separately: a coordinated level the
// aircraft holds now. A strip whose only level is the cruise is not such a
// hold, and this position gives as much of it as it owns.
func (m *Module) initialLevelHeld(ctx context.Context, input contract.Input, levelFt int) bool {
	strip, onTheBoard := m.cleared(ctx, input)
	return onTheBoard && strip.CruiseAltitudeFt > levelFt
}

// climbNotPublished is the level a climb-via clearance is going to, where the SID
// names no altitude off this aircraft's runway and onto its transition, and zero
// otherwise. Such a clearance gives nothing to climb to, so the climb is this
// position's to give. A SID that does name one is flown as published: a climb given
// here would cancel its restrictions (FAA JO 7110.65 4-3-2 e.5 note 2). With the
// runway or the procedure unknown nobody can say which it is, and none is given.
func (m *Module) climbNotPublished(ctx context.Context, state State, input contract.Input) int {
	legs, strip, via := m.climbingVia(ctx, state, input)
	if !via || highestNamed(legs) > 0 {
		return 0
	}
	return goingTo(strip)
}

// topOfSID is the level a climb-via clearance stops at: the highest altitude the SID
// names off this aircraft's runway and onto its transition. Above it nothing is
// published, so the rest of the climb is this position's to give. An aircraft that has
// levelled lower, at another altitude the SID names, has stopped there (levelledAt).
//
// It is zero while a fix still ahead on the SID is to be crossed at, at or below, or
// between altitudes, because a climb given before it would cancel that (FAA JO
// 7110.65 4-3-2 e.5 note 2).
func (m *Module) topOfSID(ctx context.Context, state State, input contract.Input) int {
	legs, _, _ := m.climbingVia(ctx, state, input)
	for i, leg := range legs {
		if leg.AltitudeFt > 0 && leg.AltitudeRule != "+" && !climbsToAnAltitude(leg) && !m.flownPast(ctx, input, legs[i:]) {
			return 0
		}
	}
	if at := levelledAt(input.World.Ownship, legs); at > 0 {
		return at
	}
	return highestNamed(legs)
}

const (
	// levelWithinFt is how near an altitude an aircraft's Mode C has to be for it to be at
	// it: the tolerance 7110.65 5-2-15 validates a readout by.
	levelWithinFt = 300.0
	// levelWithinFpm is the rate of climb or descent below which it is holding one.
	levelWithinFpm = 300.0
)

// levelledAt is the altitude these legs name that an aircraft is holding, or zero where
// it is climbing, descending or between them. A SID whose transition is crossed at or
// above 16,000 feet does not say that the climb on it stops at 5,000, and the aircraft
// does.
func levelledAt(ownship contract.AircraftState, legs []contract.ProcedureLeg) int {
	if math.Abs(ownship.VerticalSpeedFpm) >= levelWithinFpm {
		return 0
	}
	for _, leg := range legs {
		if leg.AltitudeFt > 0 && !climbsToAnAltitude(leg) &&
			math.Abs(ownship.AltitudeFtMSL-float64(leg.AltitudeFt)) < levelWithinFt {
			return leg.AltitudeFt
		}
	}
	return 0
}

// climbingVia is the SID an aircraft cleared to climb via it flies, off its runway and
// onto its transition, with the strip that says so. It reports false where it is not
// cleared so, or the runway or the procedure is not known.
func (m *Module) climbingVia(ctx context.Context, state State, input contract.Input) ([]contract.ProcedureLeg, contract.Strip, bool) {
	procedure, strip, found := m.clearedSID(ctx, input)
	if !found || !strip.Cleared() || !strip.ClimbVia || state.DepartureRunway == "" {
		return nil, strip, false
	}
	return procedure.Path(state.DepartureRunway, strip.DepartureTransition), strip, true
}

// highestNamed is the highest altitude these legs publish, or zero for none.
func highestNamed(legs []contract.ProcedureLeg) int {
	highest := 0
	for _, leg := range legs {
		if !climbsToAnAltitude(leg) {
			highest = max(highest, leg.AltitudeFt)
		}
	}
	return highest
}

// climbsToAnAltitude is a leg that ends on reaching an altitude (VA, CA). It is
// climbed through, and is no restriction.
func climbsToAnAltitude(leg contract.ProcedureLeg) bool {
	return strings.HasSuffix(leg.Path, "A")
}

// flownPast reports that the aircraft is beyond the fix of the first of these legs. A
// fix that is not found, or that nothing follows, is taken as still ahead.
func (m *Module) flownPast(ctx context.Context, input contract.Input, legs []contract.ProcedureLeg) bool {
	here, found := m.fix(ctx, input, legs[0].Fix)
	if !found {
		return false
	}
	for _, leg := range legs[1:] {
		if leg.Fix == "" || leg.Fix == legs[0].Fix {
			continue
		}
		next, found := m.fix(ctx, input, leg.Fix)
		return found && passed(input.World.Ownship, here, next)
	}
	return false
}

// climbOn climbs an aircraft that is reaching the level this position gave it,
// with further to go and more of this position's own sky above it, to the top
// of that sky.
//
// topOfClimb hands on only at the top of this airspace, so without this an
// aircraft cleared to an intermediate level would stay there until it left the
// airspace sideways.
//
// Only a level this position or the clearance actually assigned counts, never
// the one the pilot reported. An aircraft cleared to climb via its SID has the top
// of the SID (topOfSID): the clearance stops there. It waits for that level to be
// read back, for any open safety alert and any level traffic is still owed, and
// gives what the separation check allows, owing the rest, as climbTowardOthers
// does.
func (m *Module) climbOn(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	assigned := state.ClearedAltitudeFt
	if climb := state.Climb; climb != nil {
		if !climb.ReadBack {
			return contract.Outcome{}, false, nil
		}
		assigned = climb.AltitudeFt
	} else if assigned <= 0 {
		assigned = m.topOfSID(ctx, state, input)
	}
	if assigned <= 0 || len(state.AlertedTracks) > 0 || state.WantedFt != 0 || ownReadbackPending(state, input) {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	if ownship.OnGround || ownship.AltitudeFtMSL < float64(assigned-topOfClimbMarginFt) {
		return contract.Outcome{}, false, nil
	}
	going := m.goingTo(ctx, state, input)
	if going <= assigned {
		return contract.Outcome{}, false, nil
	}
	ceiling := m.assignableCeiling(ctx, input, going)
	if ceiling <= assigned {
		return contract.Outcome{}, false, nil
	}
	level, exact := m.clearLevel(ctx, input, ceiling, 0)
	if !exact {
		if level <= assigned {
			// Traffic above: the climb waits, and the next report asks again.
			return contract.Outcome{}, false, nil
		}
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: ceiling})
	} else {
		level = ceiling
	}
	next, _ := m.beyondMyAirspace(ctx, input, going)
	field, _ := m.field(ctx, input)
	outcome, err := m.issueLevel(ctx, rec, input, level, climbExpectWords(input.Flight.Callsign, level, field, next))
	return outcome, true, err
}

// assignedAltitude is what this controller last put the aircraft at, falling
// back to the clearance it is departing under, and then to what the pilot said
// on check-in.
//
// The order is by reliability: this controller's own decision, then the strip
// written by the position that cleared the aircraft, then the pilot's report,
// which has been through a radio and a transcriber.
func assignedAltitude(state State) int {
	switch {
	case state.Climb != nil:
		return state.Climb.AltitudeFt
	case state.ClearedAltitudeFt > 0:
		return state.ClearedAltitudeFt
	default:
		return state.ReportedAltitudeFt
	}
}
