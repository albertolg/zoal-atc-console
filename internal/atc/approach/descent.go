package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The descent is given with the identification: "radar contact … descend and
// maintain three thousand, expect ILS runway zero eight right approach". An
// aircraft that waits for vectors to start down has too few miles left to lose
// the altitude in. An approach control takes the arrival at the altitude the
// centre hands it over at and brings it down toward the altitude its approach
// is joined at, never below the published floor (FAA JO 7110.65 5-6-1, 4-8-1).

// identifyingDescent is the descent to give with the identification, and the
// words for it: the altitude the approach is joined at, or as far down toward
// it as every other aircraft allows (5-5-4), with the rest owed. Nothing where
// the aircraft is already near it or nothing is planned.
//
// A QNH, where there is one to give, goes with a descent to an altitude, and
// is recorded as given.
func (m *Module) identifyingDescent(ctx context.Context, rec *recorder, state State, input contract.Input,
	qnh contract.Words, setting string) (Assignment, bool) {
	target, planned := m.interceptAltitude(ctx, state, input)
	if !planned || input.World.Ownship.OnGround || input.World.Ownship.AltitudeFtMSL <= float64(target+300) {
		return Assignment{}, false
	}
	// No lower than the ground on the way allows, with the rest once past it.
	floor := m.descentFloor(ctx, state, input)
	ground := m.raisedOver(ctx, input, target, floor)
	if ground > target && input.World.Ownship.AltitudeFtMSL <= float64(ground+300) {
		oweOverGround(rec, state, target, ground)
		return Assignment{}, false
	}
	ground = m.overGroundInThousands(ctx, state, input, target, ground)
	to := ground
	if f, drawn := m.expectedFinal(ctx, state, input); drawn {
		to = m.stepped(ctx, state, input, f, target, ground)
	}
	level, exact := m.clearLevelOver(ctx, input, to, floor)
	exact = exact && to == ground
	if !exact || ground > target {
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: target, Ground: exact})
	}
	if level == 0 {
		return Assignment{}, false
	}
	words := m.descentWords(ctx, state, input, level)
	if qnh != nil {
		if airport := m.airportFor(ctx, input); !airport.FlightLevel(float64(level)) {
			words = joined(", ", words, qnh)
			rec.Add(eventAltimeterGiven, altimeterGiven{Setting: setting})
		}
	}
	if !exact {
		words = joined(", ", words, line("expect_lower"))
	}
	_, via := m.expectedConnection(ctx, state, input)
	expedite := exact && ground == target && !via && m.lateForProfile(ctx, input, target)
	if expedite {
		words = joined(", ", words, line("expedite_descent"))
	}
	return Assignment{
		ID: input.TransmissionID(), AltitudeFt: level, At: input.Since(), Expedite: expedite,
		Phrase: contract.PhraseOf(address(input.Flight.Callsign, then(words, "."))),
	}, true
}

// An arrival handed over far too high is told to expedite its descent. FAA JO
// 7110.65 4-5-7 keeps "expedite" for when prompt compliance is needed, and a
// plain "descend and maintain" leaves the aircraft coming down at its own rate
// while the miles run out. It is said only with a descent all the way to the
// join altitude: where traffic stops the descent short, hurrying the aircraft
// would hurry it toward the traffic. Restating the altitude later without it
// cancels it (4-5-7 e note), which is how every later descent here is said.

// lateForProfile reports an aircraft too high to come down to an altitude at
// three miles to the thousand feet in the straight-line distance left to the
// field: the shortest it can be flown in, so a downwind only adds to the
// miles and never makes it late.
func (m *Module) lateForProfile(ctx context.Context, input contract.Input, targetFt int) bool {
	ownship := input.World.Ownship
	field := m.airportFor(ctx, input)
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if !ownshipPosition.Usable() || !fieldPosition.Usable() {
		return false
	}
	toLoseFt := ownship.AltitudeFtMSL - float64(targetFt)
	if toLoseFt <= 0 {
		return false
	}
	return ownshipPosition.DistanceNM(field.Position()) < toLoseFt/1000*descentMilesPerThousandFt
}

// A descent on the arrival.
//
// What a descent does to an arrival's published restrictions depends on the
// state:
//   - FAA: "descend and maintain" cancels the arrival's altitudes and leaves
//     its speeds in force (FAA JO 7110.65 4-5-7).
//   - Canada: the aircraft descends on the arrival's profile, and every charted
//     restriction above the assigned altitude stays mandatory unless cancelled;
//     its speeds stay too (TC AIM RAC 9.2.3.5, 9.2.3.6).
//   - ICAO: a clearance to an aircraft on a STAR with published level or speed
//     restrictions still ahead "shall indicate if such restrictions are to be
//     followed or are cancelled" (Doc 4444 6.5.2.4.1). "Descend to" is for a
//     STAR with none left (6.5.2.4.2).
//
// So only ICAO needs it said: "descend via STAR to three thousand feet, cancel
// level restrictions", which cancels the levels and keeps the speeds. With only
// speeds ahead it is "descend via STAR to (level)", which keeps them.

// descentWords is a descent to a level, said for the arrival the aircraft may
// still be flying.
func (m *Module) descentWords(ctx context.Context, state State, input contract.Input, level int) contract.Words {
	field := m.airportFor(ctx, input)
	if join, via := m.expectedConnection(ctx, state, input); via && join.restricted != "" && state.Vectoring == nil {
		// Kept on the altitudes the arrival publishes, between the mountains
		// its approach turns through.
		return viaArrivalWords(join, level, field)
	}
	words := assignWords(verbDescend, level, field)
	if field.Standard() != contract.StandardICAO || state.Vectoring != nil || state.Approach != nil {
		return words
	}
	runway := state.Runway
	if runway == "" {
		_, runway, _ = m.expectedFor(ctx, state, input, "")
	}
	points, nearest, flying := m.onArrival(ctx, state, input, field, runway)
	if !flying {
		return words
	}
	levels := false
	for _, ahead := range points[nearest+1:] {
		if ahead.leg.AltitudeFt > 0 {
			levels = true
		}
	}
	speed, _, _ := m.publishedSpeed(ctx, state, input, runway)
	if !levels && speed == 0 {
		return words
	}
	words = line("descend_via_star", "level", levelPhrase(level, field))
	if levels {
		words = joined(", ", words, line("cancel_level_restrictions"))
	}
	return words
}

// withDescent is a transmission with the descent said after it, the descent
// alone being what is read back.
func withDescent(spoken contract.Words, callsign string, descent Assignment) contract.Words {
	return joined(" ", spoken, address("", contract.Unaddressed(strings.TrimSpace(callsign), descent.Words())))
}

// A descent given with a heading is checked against traffic along the heading
// given, not the one being flown. An assigned altitude must be separated from
// every other aircraft along the path the aircraft is about to fly (FAA JO
// 7110.65 5-5-4, 4-5-1).

// separatedDescent is how far down toward an altitude an aircraft about to fly
// a heading can be given: the altitude itself where it is separated, the
// nearest separated level above it where it is not, and zero where none is. The
// rest is recorded as owed. An arrival turning in ahead from the other side of
// final keeps it a thousand feet higher (stepped), and so may the ground along
// the heading at groundFt, whose rest is the caller's to owe.
func (m *Module) separatedDescent(ctx context.Context, rec *recorder, state State, input contract.Input, f final, trueHeading float64, targetFt, groundFt int) int {
	if state.sinceTerrainAlert(input.Since()) {
		return 0
	}
	lowest := m.overGroundInThousands(ctx, state, input, targetFt, m.raisedOver(ctx, input, targetFt, groundFt))
	to := m.stepped(ctx, state, input, f, targetFt, lowest)
	level, exact := m.clearLevelOver(ctx, input.OnHeading(trueHeading), to, groundFt)
	if (!exact || to != lowest) && state.WantedFt != targetFt {
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: targetFt})
	}
	return level
}

// descent is a pilot asking to come down: to where the approach they expect is
// joined, or the altitude they asked for where that is higher, and never below
// the published sector altitude or the ground on the way. Where no approach
// says how low that is the answer is no, and the approach clearance is what
// brings them down.
func (m *Module) descent(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Approach != nil {
		// Cleared for the approach and asking for a level: that is the level to
		// hold until established. It is given as an instruction, because after a
		// bare roger the pilot's readback of the level would be checked against
		// the approach clearance.
		requested, given := requestedAltitude(judged.Slot("altitude_ft"))
		if given {
			// Held over terrain, so never below the floor where the aircraft is
			// (see floorAt).
			if field, issue := m.field(ctx, input); issue == "" {
				floor, _ := field.SafeAltitudeAt(input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg)
				if m.belowSectors(ctx, input) {
					floor = m.lowestOver(ctx, input, []geo.Point{input.World.Ownship.Position()})
				}
				requested = m.raisedOver(ctx, input, max(requested, roundUpHundred(floor)), m.descentFloor(ctx, state, input))
			}
		}
		if !given || float64(requested) >= input.World.Ownship.AltitudeFtMSL-300 {
			return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
		}
		if level, exact := m.clearLevel(ctx, input, requested); !exact {
			// As anywhere else, only as far down as is separated.
			text := m.unableTrafficWords(ctx, input, requested, level)
			if level == 0 {
				return rec.speak(input, contract.CategoryAdvisory, text)
			}
			return m.issueLevel(ctx, rec, input, level, text)
		}
		assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: requested, At: input.Since(),
			Phrase: contract.PhraseOf(holdUntilEstablishedWords(callsign, requested, state.Approach.Kind, m.airportFor(ctx, input)))}
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
		return rec.instruct(input, contract.CategoryInstruction, assignment.Words(), m.assignmentElements(ctx, input, assignment, state.Assigned),
			readbacks.Arm(assignment.ID, input.Since()))
	}
	if floor, planned := m.interceptAltitude(ctx, state, input); planned {
		// Down to the altitude the approach is joined at, or the one they asked
		// for where that is higher.
		target := floor
		if requested, given := requestedAltitude(judged.Slot("altitude_ft")); given && requested > floor {
			target = requested
		}
		if float64(target) >= input.World.Ownship.AltitudeFtMSL-300 {
			return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
		}
		ground := m.descentFloor(ctx, state, input)
		lowest := m.raisedOver(ctx, input, target, ground)
		oweOverGround(rec, state, target, lowest)
		if float64(lowest) >= input.World.Ownship.AltitudeFtMSL-300 {
			// The ground on the way keeps it where it is until it is past.
			return rec.speak(input, contract.CategoryAdvisory, unableLowerWords(callsign, false, ""))
		}
		// Separated from every other aircraft, or as far down as is (FAA JO
		// 7110.65 5-5-4, 4-5-1). The rest is owed.
		if level, exact := m.clearLevelOver(ctx, input, lowest, ground); !exact {
			rec.Add(eventLevelOwed, levelOwed{AltitudeFt: target})
			text := m.unableTrafficWords(ctx, input, target, level)
			if level == 0 {
				return rec.speak(input, contract.CategoryAdvisory, text)
			}
			return m.issueLevel(ctx, rec, input, level, text)
		}
		assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: lowest, At: input.Since(),
			Phrase: contract.PhraseOf(address(callsign, then(m.descentWords(ctx, state, input, lowest), ".")))}
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
		return rec.instruct(input, contract.CategoryInstruction, assignment.Words(), m.assignmentElements(ctx, input, assignment, state.Assigned),
			readbacks.Arm(assignment.ID, input.Since()))
	}
	field, _ := m.field(ctx, input)
	observation, known := m.observed(ctx, input)
	available := !known || visualConditions(observation)
	return rec.speak(input, contract.CategoryAdvisory,
		unableLowerWords(callsign, available && !state.FieldInSight, fieldName(field)))
}

// requestedAltitude is the altitude the pilot asked for, in feet: a whole
// hundred feet between one thousand and the flight levels. Anything else is a
// transcription rather than a request.
func requestedAltitude(spoken string) (int, bool) {
	feet := 0
	digits := 0
	for _, char := range spoken {
		if char >= '0' && char <= '9' {
			feet = feet*10 + int(char-'0')
			digits++
		}
	}
	if digits == 0 || feet < 1000 || feet > 18000 || feet%100 != 0 {
		return 0, false
	}
	return feet, true
}

// interceptAltitude is the altitude this position brings an arrival down to
// before it is cleared: the one the approach it will fly is joined at, read
// from that approach's final segment. The runway is the one the pilot named or
// the one in use; the approach is the one this position would run them onto.
// Not planned where none of that is published.
func (m *Module) interceptAltitude(ctx context.Context, state State, input contract.Input) (int, bool) {
	runway := state.Runway
	if runway == "" {
		inUse, known := m.runwayInUse(ctx, input)
		if !known {
			return 0, false
		}
		runway = inUse
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return 0, false
	}
	published := field.Approaches(runway)
	if len(published) == 0 {
		return 0, false
	}
	chosen, _, found := m.expectedFor(ctx, state, input, runway)
	if !found {
		return 0, false
	}
	if curvedFinal(chosen) {
		if f, drawn := m.publishedApproach(ctx, input, runway, chosen); drawn {
			return f.startsAtFt(0), true
		}
	}
	_, altitude := publishedFinal(chosen)
	if altitude <= 0 {
		return 0, false
	}
	// Never below the ground where it is joined (overJoin).
	f, drawn := m.finalFor(ctx, input, runway, chosen)
	altitude += f.parallelFt
	if drawn && !m.onPublishedArrival(ctx, state, input) {
		return max(altitude, f.joinGroundFt, f.floorAt(input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg)), true
	}
	// Nor below the terrain floor where the aircraft is (see floorAt).
	floor, _ := field.SafeAltitudeAt(input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg)
	return max(altitude, roundUpHundred(floor), f.joinGroundFt), true
}

// aboveJoin reports an aircraft assigned — or, assigned nothing, flying — more
// than a hundred feet above the altitude its approach is joined at.
func aboveJoin(state State, input contract.Input, join int) bool {
	if state.Assigned != nil && state.Assigned.AltitudeFt > 0 {
		return state.Assigned.AltitudeFt > join+100
	}
	return input.World.Ownship.AltitudeFtMSL > float64(join+100)
}
