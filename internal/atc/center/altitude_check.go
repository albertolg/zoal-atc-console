package center

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Altitude deviations.
//
// Replaying the CYUL–KMIA flight, Center believed AC21 was at flight level
// three eight zero while its Mode C showed it descending through the twenties.
// It alerted with "climb and maintain flight level two five zero" to an
// aircraft coming down away from the traffic, and later gave back "climb and
// maintain flight level three eight zero" at nineteen thousand feet: every
// decision built on a level the aircraft was not flying, and nobody asked.
//
// A Mode C readout within 300 feet of the level is the aircraft at it (FAA JO
// 7110.65 5-2-15). One that reached its level and is now 300 feet or
// more off it has deviated, and a controller asks before building anything on
// either number: "verify assigned altitude flight level three eight zero,
// showing flight level two four five". Until the pilot answers, separation is
// worked from where the aircraft is, and no level is given back. The answer is
// reconciled with a clearance from where the aircraft is, or, where the pilot
// says the assigned level and the readout disagrees at a flight level, an
// altimeter check (5-2-15: 29.92 at and above FL180).
//
// The 300 feet is the FAA's, and it is used in Canada too until NAV CANADA's
// own figure is confirmed. Climbing or descending toward a level is never a
// deviation: one is only counted after the aircraft has been seen at the level,
// which an aircraft passing through it also is — an overshoot is caught by
// the same rule. But only once the pilot has heard the level: a level the
// aircraft goes through while the instruction is still being spoken is not
// one it overshot. Into Punta Cana ACA252 was "seen at" flight level three
// seven zero one second after it was assigned, descending at 2,400 feet a
// minute, and asked to verify it ten seconds later — five seconds before the
// instruction had played in the cockpit (C89).

// readout is the aircraft's Mode C as compared with a level: its pressure
// altitude at a flight level, its altitude above sea level below them
// (contract.AircraftState.ReadoutFt).
func readout(ownship contract.AircraftState, levelFt int) float64 {
	return ownship.ReadoutFt(levelFt >= flightLevelFloorFt)
}

// levelToleranceFt is how far a Mode C readout may be from a level and still be
// at it.
const levelToleranceFt = 300

// believedLevel is the level this position holds for the aircraft.
func (m *Module) believedLevel(ctx context.Context, state State, input contract.Input) int {
	return m.assignedAltitude(ctx, state, input)
}

// noteLevelReached records the aircraft seen at the level it is believed to be
// going to, once per level.
func (m *Module) noteLevelReached(ctx context.Context, rec *recorder, state State, input contract.Input) {
	believed := m.believedLevel(ctx, state, input)
	if believed <= 0 || state.EstablishedFt == believed {
		return
	}
	if assigned := state.Assigned; !state.DescendVia && assigned != nil && assigned.AltitudeFt == believed &&
		!assigned.Heard && !assigned.ReadBack {
		// Not yet heard: an aircraft passing through a level it has not been
		// told to stop at is not at it (C89).
		return
	}
	if math.Abs(readout(input.World.Ownship, believed)-float64(believed)) < levelToleranceFt {
		rec.Add(eventLevelReached, levelReached{AltitudeFt: believed})
	}
}

// deviating reports an aircraft that has been at its level and is now off it
// by the tolerance or more.
func (m *Module) deviating(ctx context.Context, state State, input contract.Input) (int, bool) {
	believed := m.believedLevel(ctx, state, input)
	if believed <= 0 || state.EstablishedFt != believed || input.World.Ownship.OnGround {
		return believed, false
	}
	return believed, math.Abs(readout(input.World.Ownship, believed)-float64(believed)) >= levelToleranceFt
}

// verifyAltitude asks about an aircraft off its level, once per level.
func (m *Module) verifyAltitude(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	believed, off := m.deviating(ctx, state, input)
	if !off {
		return contract.Outcome{}, false, nil
	}
	if state.QueriedFt == believed {
		return m.fallingUnanswered(rec, state, input, believed)
	}
	observed := int(math.Round(readout(input.World.Ownship, believed)/100) * 100)
	rec.Add(eventAltitudeQueried, altitudeQueried{
		AssignedFt: believed, ObservedFt: observed, Turns: input.Flight.TurnsCaptured})
	outcome, err := rec.speak(input, contract.CategoryAdvisory,
		verifyAltitudeWords(input.Flight.Callsign, believed, observed))
	return outcome, true, err
}

// How far below its level, and below where it was when asked, an aircraft that
// has not answered is asked again. They are this console's: three thousand feet
// is past any overshoot or altimeter error, and another thousand since the
// question is an aircraft still going down.
const (
	fallingFt      = 3000
	fallingSinceFt = 1000
)

// fallingUnanswered asks once more, and asks what is happening rather than
// which level, when the aircraft said nothing to the verify and has gone on
// down.
//
// DAL1561 lost its engines at flight level four zero zero, was asked to verify
// it at three niner seven, and heard nothing else in twelve minutes and thirty
// thousand feet (#1386). It is a question: this position does not know it is an
// emergency, and a pilot who has called since the verify is already talking.
func (m *Module) fallingUnanswered(rec *recorder, state State, input contract.Input, believed int) (contract.Outcome, bool, error) {
	here := readout(input.World.Ownship, believed)
	if state.Emergency != nil || state.DescentQueriedFt == believed ||
		input.Flight.TurnsCaptured > state.QueriedAtTurn ||
		float64(believed)-here < fallingFt || float64(state.QueriedShowingFt)-here < fallingSinceFt {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventDescentQueried, descentQueried{AssignedFt: believed})
	outcome, err := rec.speak(input, contract.CategoryAdvisory, address(input.Flight.Callsign,
		line("showing_descending", "showing", spokenAltitude(int(math.Round(here/100)*100)))))
	return outcome, true, err
}

// reconcileAltitude answers the pilot's reply to a verify, where the reply says
// a level.
func (m *Module) reconcileAltitude(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, bool, error) {
	believed, off := m.deviating(ctx, state, input)
	if !off || state.QueriedFt != believed {
		return contract.Outcome{}, false, nil
	}
	reported, said := requestedAltitude(judged.Slot("altitude_ft"))
	if !said {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	if math.Abs(float64(reported-believed)) < levelToleranceFt && ownship.AltitudeFtMSL >= flightLevelFloorFt &&
		!state.AltimeterQueried {
		// The pilot is where they were told to be by their own altimeter and
		// the readout says otherwise: the altimeter is the first suspect.
		rec.Add(eventAltimeterQueried, altimeterQueried{AssignedFt: believed})
		outcome, err := rec.speak(input, contract.CategoryAdvisory, verifyAltimeterWords(input.Flight.Callsign, input.Station.Standard()))
		return outcome, true, err
	}
	if math.Abs(float64(reported-believed)) < levelToleranceFt {
		// The altimeter has been checked and the pilot still says the level
		// they were given. That is their answer, and it is also a readback of
		// the level: the reply goes where a readback goes. Reissuing the same
		// level here is what looped out of Cleveland — every "climb and
		// maintain flight level three eight zero, Air Canada 21" answered with
		// "climb and maintain flight level three eight zero", and a reminder.
		return contract.Outcome{}, false, nil
	}
	level, found := m.levelFromHere(ctx, state, input)
	if !found || level == believed {
		return contract.Outcome{}, false, nil
	}
	assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: level}
	if here := readout(ownship, level); math.Abs(here-float64(level)) < levelToleranceFt {
		assignment.Phrase = contract.PhraseOf(maintainWords(input.Flight.Callsign, level, input.Station.Standard()))
	} else {
		assignment.Phrase = contract.PhraseOf(altitudeWords(input.Flight.Callsign, level, float64(level) > here, input.Station.Standard()))
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input),
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// levelFromHere is the thousand nearest the aircraft that is separated from
// everybody, then the ones either side of it, and never one below the ground's
// minimum for an aircraft off its published route.
func (m *Module) levelFromHere(ctx context.Context, state State, input contract.Input) (int, bool) {
	ownship := input.World.Ownship
	nearest := int(math.Round(readout(ownship, int(ownship.AltitudeFtMSL))/1000)) * 1000
	for _, step := range []int{0, -1000, 1000, -2000, 2000} {
		level := nearest + step
		if level <= 0 {
			continue
		}
		if _, lost := m.conflict(ctx, input, level); !lost && m.groundFloor(ctx, state, input, level) == 0 {
			return level, true
		}
	}
	return 0, false
}

type levelReached struct {
	AltitudeFt int `json:"altitudeFt"`
}

type altitudeQueried struct {
	AssignedFt int `json:"assignedFt"`
	ObservedFt int `json:"observedFt"`
	// Turns is how many transmissions the pilot had made when asked.
	Turns uint64 `json:"turns,omitempty"`
}

// descentQueried is an aircraft still falling after the verify went unanswered,
// asked what it intends.
type descentQueried struct {
	AssignedFt int `json:"assignedFt"`
}

type altimeterQueried struct {
	AssignedFt int `json:"assignedFt"`
}

func verifyAltitudeWords(callsign string, assignedFt, observedFt int) contract.Words {
	return address(callsign, line("verify_assigned_altitude",
		"level", spokenAltitude(assignedFt), "showing", spokenAltitude(observedFt)))
}

// verifyAltimeterWords is 5-2-15's question for an aircraft at or above FL180
// whose readout is invalid: "VERIFY USING TWO NINER NINER TWO AS YOUR
// ALTIMETER SETTING", then "VERIFY FLIGHT LEVEL". It used to say "verify
// altimeter two niner niner two", which is no phraseology and sounds like a
// setting being given rather than one being checked.
func verifyAltimeterWords(callsign string, standard contract.Standard) contract.Words {
	// Above the transition level outside North America the setting is the
	// standard 1013 hectopascals, not 29.92 inches, and ICAO's question is
	// "check altimeter setting and confirm level" (Doc 4444).
	if standard.ICAOFamily() {
		return address(callsign, line("check_altimeter"))
	}
	return address(callsign, line("verify_standard_altimeter"))
}

func maintainWords(callsign string, feet int, standard contract.Standard) contract.Words {
	return address(callsign, then(assignWords(verbMaintain, feet, standard), "."))
}
