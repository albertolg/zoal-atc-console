package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// climb is a pilot asking for an altitude.
//
// A controller may not climb an aircraft into airspace it does not own, so the
// published boundary decides this and not the number: the same question is
// asked of the airspace at the altitude requested as at the altitude flown, and
// a different answer means the climb belongs to somebody this console has no
// way to coordinate with yet.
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
		// They already have it and are asking again.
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

// climbTowardOthers answers a request for a level in somebody else's
// airspace with as much of it as this position owns (P51).
//
// Out of Atlanta, DAL1500 was on "climb via SID" — no level on the strip for
// this position to confirm, so check-in gave none — and asked for flight
// level three five zero at seven thousand feet. It was told "unable higher,
// expect higher from Atlanta Center": no level, and a centre with no
// frequency. Thirty-seven seconds later, at 9,278 feet and still inside
// Atlanta's terminal area, the pilot left the frequency for one nobody
// works and flew to FL324 talking to no one. The handoff that would have
// given the centre's frequency waits for the boundary, and the aircraft was
// gone before it got there.
//
// A terminal controller asked for the flight levels climbs the aircraft to
// the top of its own airspace and says who gives the rest, which is what
// check-in already does with a strip's cruise. The same ceiling walk finds
// the level, the same separation check bounds it, and topOfClimb hands the
// aircraft on with the centre's frequency once it gets there.
//
// It refuses outright only where there is nothing to give: no level of its
// own above the aircraft, or a level already held at or above that ceiling,
// which is not this position's to take away (P47).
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
	// Higher than it has, so the ground ahead does not refuse it (terrain.go).
	level, exact := m.clearLevel(ctx, input, ceiling, 0)
	if !exact {
		if level <= 0 || assignedAltitude(state) >= level {
			return refuse()
		}
		// Part way, with the rest of this position's own airspace owed, as
		// at check-in. The centre's part is still the centre's.
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: ceiling})
	} else {
		level = ceiling
	}
	field, _ := m.field(ctx, input)
	return m.issueLevel(ctx, rec, input, level, climbExpectWords(callsign, level, field, next))
}

// initialLevelHeld reports a strip whose level is the initial one Delivery
// cleared, below a cruise it carries separately: a level the facility
// coordinated, which the aircraft holds now. A strip whose one level is the
// whole flight — FL340 out of Ottawa, with no cruise beside it — is the
// cruise, and this position gives as much of it as it owns.
func (m *Module) initialLevelHeld(ctx context.Context, input contract.Input, levelFt int) bool {
	strip, onTheBoard := m.cleared(ctx, input)
	return onTheBoard && strip.CruiseAltitudeFt > levelFt
}

// climbOn climbs an aircraft that is reaching the level this position gave it,
// with further to go and more of this position's own sky above it, to the top
// of that sky (P56).
//
// Out of Punta Cana on 25 November, ACA252 was cleared to one one thousand
// with FL380 filed, checked in, and was told "climb to one one thousand feet".
// Punta Cana's terminal area goes to 15,500. Nothing else was said for six and
// a half minutes. topOfClimb hands on only at the top of this airspace, and
// leavingAhead only toward a centre, so the aircraft sat at eleven thousand
// until it flew out of the side into Santo Domingo's terminal area, and was
// handed to Las Americas Approach rather than to the centre. A terminal
// controller climbs a departure bound for the flight levels as high as its own
// airspace goes, and the top of the climb hands it on from there.
//
// Only a level this position or the clearance actually assigned counts, never
// the one the pilot reported. It waits for that level to be read back, for any
// open safety alert and any level traffic is still owed, and gives what the
// same separation check allows, owing the rest, as climbTowardOthers does.
func (m *Module) climbOn(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	assigned := state.ClearedAltitudeFt
	if climb := state.Climb; climb != nil {
		if !climb.ReadBack {
			return contract.Outcome{}, false, nil
		}
		assigned = climb.AltitudeFt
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
			// Traffic above: the climb waits for it, and the next report asks
			// again.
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
// The order is how sure each one is. A climb this controller issued is its own
// decision. The strip is the record the position that cleared the aircraft
// wrote down. What the pilot reported is hearsay about that record — usually
// right, and the only one of the three that has been through a radio and a
// transcriber — so it answers only when nothing better does.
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
