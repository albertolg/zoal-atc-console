package center

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The level an aircraft is taken to be going to, where nobody here gave it one
// (C106).
//
// "Flight level one niner eight" from an aircraft climbing to three five zero
// is where it is, not where it is going. Out of Washington NER12 had no strip,
// so that report was the best Washington Center had; New York and Boston were
// each handed it as the assigned level, and Boston sent an aircraft level at
// cruise down to flight level two one zero for traffic twenty thousand feet
// below it.

// handedID is the assignment a level from the last position stands under.
const handedID = "handoff"

// flownTo reports an aircraft holding a level, or changing level toward one.
// An
// aircraft level somewhere else, or going the other way, is not on its way there.
func flownTo(ownship contract.AircraftState, levelFt int) bool {
	toGo := float64(levelFt) - readout(ownship, levelFt)
	switch rate := ownship.VerticalSpeedFpm; {
	case rate >= trendingFpm:
		return toGo >= levelToleranceFt
	case rate <= -trendingFpm:
		return toGo <= -levelToleranceFt
	}
	return math.Abs(toGo) < levelToleranceFt
}

// standing is the level the aircraft has been assigned, or nil. One this
// position gave always stands. One that came with a handoff stands where some
// position recorded giving it, or the aircraft is flying to it; otherwise it is
// hearsay passed along as an assignment.
func (m *Module) standing(ctx context.Context, state State, input contract.Input) *Assignment {
	assigned := state.Assigned
	if assigned == nil || assigned.ID != handedID || m.levels == nil ||
		state.EstablishedFt == assigned.AltitudeFt || flownTo(input.World.Ownship, assigned.AltitudeFt) {
		return assigned
	}
	given, found, err := m.levels.Assigned(ctx, input.Flight.ID)
	if err != nil || (found && given.AltitudeFt == assigned.AltitudeFt) {
		return assigned
	}
	return nil
}

// whereItIs is whether a level said of an aircraft is where it already is, rather
// than where it is going.
func whereItIs(readoutFt, levelFt int) bool {
	return math.Abs(float64(levelFt-readoutFt)) < levelToleranceFt
}

// reported is the level the pilot or Departure said the aircraft was going to,
// until it has gone past it, or the one the pilot said it was at, for as long
// as it is holding it.
//
// It is measured from where the aircraft was when it was said, not from how
// fast it is climbing now: an aircraft that eases off for a few seconds on the
// way up, as NER12 did, has not changed where it is going.
func reported(state State, ownship contract.AircraftState) int {
	level := state.ReportedAltitudeFt
	if level <= 0 {
		return 0
	}
	if whereItIs(state.ReportedFromFt, level) {
		if flownTo(ownship, level) {
			return level
		}
		return 0
	}
	toGo := float64(level) - readout(ownship, level)
	if level < state.ReportedFromFt {
		toGo = -toGo
	}
	if toGo <= -levelToleranceFt {
		return 0
	}
	return level
}
