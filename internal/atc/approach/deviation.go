package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival that reads back its vectors and does not fly them, often because
// the autopilot is still flying the filed route.
//
// It is told so: "check heading, turn right heading two zero five", "check
// altitude, descend and maintain two thousand". That is said once for each
// instruction, after the time it takes to turn and to level, so an aircraft
// still rolling out is not corrected. It is never said once an approach
// clearance has handed the aircraft its own navigation.

const (
	// offHeadingDeg is how far from the heading it was given an aircraft flies
	// before it is told to check it. It is wider than onHeadingDeg, which says
	// an aircraft has finished turning, by the drift an aircraft holding a
	// heading in a crosswind still shows.
	offHeadingDeg = 30.0
	// offLevelFt is how far above the altitude it was given an aircraft
	// levels before it is told to check it: the Mode C tolerance (FAA JO
	// 7110.65 5-2-15).
	offLevelFt = 300.0
	// levelBandFt is how far the altitude may wander and still be the same
	// level the aircraft is holding.
	levelBandFt = 200.0
	// levelHeldWindow is how long an aircraft holds a level above its
	// assignment before that is a level-off rather than a pause.
	levelHeldWindow = 45 * time.Second
)

// LevelHeld is an arrival on vectors seen holding one altitude above the one
// it was assigned: the altitude, and since when.
type LevelHeld struct {
	AltitudeFt int       `json:"altitudeFt"`
	Since      time.Time `json:"since"`
}

// levelHeld is the event that marks it; AltitudeFt zero clears it.
type levelHeld struct {
	AltitudeFt int       `json:"altitudeFt,omitempty"`
	At         time.Time `json:"at"`
}

// aboveAssignment reports an arrival on vectors more than offLevelFt above
// the altitude it was given.
func aboveAssignment(state State, input contract.Input) bool {
	assigned := state.Assigned
	return state.Vectoring != nil && state.Approach == nil && assigned != nil && assigned.AltitudeFt > 0 &&
		input.World.Ownship.AltitudeFtMSL-float64(assigned.AltitudeFt) >= offLevelFt
}

// noteLevelHeld keeps the mark of the level an arrival above its assignment
// is holding: set where it is, moved when it leaves the band, cleared when it
// is no longer above.
func noteLevelHeld(rec *recorder, state State, input contract.Input) {
	held := state.LevelHeld
	if !aboveAssignment(state, input) {
		if held != nil {
			rec.Add(eventLevelHeld, levelHeld{})
		}
		return
	}
	altitude := input.World.Ownship.AltitudeFtMSL
	if held != nil && math.Abs(altitude-float64(held.AltitudeFt)) <= levelBandFt {
		return
	}
	rec.Add(eventLevelHeld, levelHeld{AltitudeFt: int(math.Round(altitude)), At: input.Since()})
}

// offVectors says the heading and the altitude again to an arrival on vectors
// that is not flying them, once per instruction.
func (m *Module) offVectors(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring, assigned := state.Vectoring, state.Assigned
	if vectoring == nil || state.Approach != nil || assigned == nil || !assigned.ReadBack ||
		assigned.Orbit || assigned.Check || assigned.At.IsZero() ||
		input.Since().Sub(assigned.At) < turningWindow {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	offHeading := assigned.HeadingDeg > 0 &&
		math.Abs(angleBetween(ownship.HeadingDeg, assigned.HeadingTrueDeg)) > offHeadingDeg
	if offHeading {
		// Not turned back toward ground above the level it has: another heading
		// is turnAgain's.
		back := m.wayOn(ctx, state, input, ownship.Vectored(assigned.HeadingTrueDeg), assigned.HeadingTrueDeg)
		if needed := m.lowestOver(ctx, input, back.points()); !m.clears(ctx, input, m.goingTo(ctx, state, input), needed) {
			offHeading = false
		}
	}
	held := state.LevelHeld
	offLevel := held != nil && aboveAssignment(state, input) && input.Since().Sub(held.Since) >= levelHeldWindow
	if !offHeading && !offLevel {
		return contract.Outcome{}, false, nil
	}
	check := *assigned
	check.ID, check.At = input.TransmissionID(), input.Since()
	check.Heard, check.ReadBack, check.Check = false, false, true
	check.SpeedKts, check.SpeedResumed, check.Expedite, check.Turn = 0, false, false, contract.TurnEither
	var said []contract.Words
	var elements []contract.Element
	check.LevelKept, check.HeadingKept = !offLevel, !offHeading
	if offHeading {
		check.Turn = turnWord(ownship.HeadingDeg, assigned.HeadingTrueDeg)
		said = append(said, line("check_heading"), headingClause(check.Turn, check.HeadingDeg))
		elements = append(elements, contract.FlyHeading(check.HeadingDeg, check.Turn))
	}
	if offLevel {
		said = append(said, line("check_altitude"),
			assignWords(verbDescend, assigned.AltitudeFt, m.airportFor(ctx, input)))
		elements = append(elements, m.levelElement(ctx, input, assigned.AltitudeFt))
	}
	words := address(input.Flight.Callsign, then(joined(", ", said...), "."))
	check.Phrase = contract.PhraseOf(words)
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: check})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, words, elements,
		readbacks.Arm(check.ID, input.Since()))
	return outcome, true, err
}
