package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Up to the altitude the final is joined at.
//
// An arrival is held at that altitude until it is established, and arrivals to
// parallels are kept a thousand feet apart by it (parallel.go). One put on
// vectors from below, as after a go-around with Tower, is therefore climbed to
// it with the vector, once that is separated along the heading it is given (FAA
// JO 7110.65 5-5-4, 5-9-7). Where it is not, the heading is given alone, and
// every report looks again (climbToJoin). Nothing is recorded as owed for it: a
// level owed outlives the vectors, and a climb must not be said to an aircraft
// cleared for its approach.

// leftBelowJoin reports an arrival that nothing this position gave it takes up
// to where its final is joined. One assigned a level is judged by that, wherever
// it is on the way to it. An aircraft in distress is not climbed for the sake of
// the others.
func (f *final) leftBelowJoin(state State, input contract.Input) bool {
	if f.interceptFt <= 0 || state.Emergency != nil {
		return false
	}
	// Not the sector altitude under the aircraft, which changes along a
	// downwind: that raises the level given, and is no reason to give one.
	lowest := max(f.interceptFt+f.parallelFt, f.joinGroundFt) - leastStepFt
	if assigned, known := assignedLevel(state); known {
		return assigned < lowest
	}
	return input.World.Ownship.AltitudeFtMSL < float64(lowest)
}

// separatedJoin is the level to give an arrival left below the join: toFt where
// it is separated, as far toward it as is, and zero where that is no more than
// the aircraft is already going to. No level under groundFt is given.
func (m *Module) separatedJoin(ctx context.Context, state State, input contract.Input, toFt, groundFt int) int {
	level, exact := m.clearLevelOver(ctx, input, toFt, groundFt)
	if !exact && level <= m.goingTo(ctx, state, input) {
		return 0
	}
	return level
}

// climbToJoin gives an arrival already on vectors the altitude its final is
// joined at, where traffic kept it from being given with the first of them, or
// it was left lower by anything since.
func (m *Module) climbToJoin(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Vectoring == nil || state.Approach != nil {
		return contract.Outcome{}, false, nil
	}
	if len(state.AlertedTracks) > 0 && input.Since().Sub(state.AlertedAt) < alertHold {
		// Stopped short of traffic a moment ago.
		return contract.Outcome{}, false, nil
	}
	f, _, drawn := m.vectoredApproach(ctx, input, *state.Vectoring)
	if !drawn || !f.leftBelowJoin(state, input) || m.otherIsClimbed(ctx, state, input) {
		return contract.Outcome{}, false, nil
	}
	ground := m.descentFloor(ctx, state, input)
	join := f.joinAltitude(input.World.Ownship)
	to := m.raisedOver(ctx, input, join, ground)
	climbed := input.World.Ownship
	climbed.AltitudeFtMSL = float64(to)
	if state.Vectoring.Base && f.tooHigh(climbed) {
		// Too close in on its base: from there it would meet the final above
		// the glidepath.
		return contract.Outcome{}, false, nil
	}
	level := m.separatedJoin(ctx, state, input, to, ground)
	if level == 0 {
		return contract.Outcome{}, false, nil
	}
	oweOverGround(rec, state, join, level)
	outcome, err := m.issueOverGround(ctx, rec, state, input, level, m.verbTo(ctx, input, level))
	return outcome, true, err
}
