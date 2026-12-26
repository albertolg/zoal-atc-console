package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The level an arrival waits at.
//
// Every arrival to a runway is brought down to the one altitude its approach is
// joined at, so those still on their downwinds would be level with the ones turning
// in. One that has not been given its base is kept a thousand feet above while
// another to the same runway is low and near (FAA JO 7110.65 5-5-4), and comes down
// with the base.

// waitingClearNM is how near another arrival is before this one is kept above it:
// twice the radar minimum, because either may be about to turn.
const waitingClearNM = 2 * terminalMinimumNM

// waitsAbove reports an arrival still to be given its base with another to this
// runway near it, at the altitude the approach is joined at or lower. One
// established on the final is not about to turn, and holds nobody up.
//
// Not where a parallel's arrivals join at the level it would wait at (riseFor):
// it would be level with them instead.
func (m *Module) waitsAbove(ctx context.Context, state State, input contract.Input, f final) bool {
	if state.Emergency != nil || state.Approach != nil || state.Vectoring != nil && state.Vectoring.Base ||
		curvedFinal(f.procedure) || f.parallelAbove {
		return false
	}
	ownship := input.World.Ownship
	position, above := ownship.Position(), float64(f.joinAltitude(ownship)+oppositeBaseFt-levelWithFt)
	for _, other := range m.sequence(ctx, input, f) {
		if other.track.AltitudeFtMSL >= above || f.established(trackState(other.track)) || position.DistanceNM(other.track.Position()) >= waitingClearNM {
			continue
		}
		if runway := m.landingOn(ctx, input, other.track); runway == "" || runway == f.runway {
			return true
		}
	}
	return false
}

// waitingLevel is as much of an owed level as an arrival is given while it waits:
// a thousand feet above it near one already down, if it is not below that.
func (m *Module) waitingLevel(ctx context.Context, state State, input contract.Input, wantedFt int) int {
	above := wantedFt + oppositeBaseFt
	if input.World.Ownship.AltitudeFtMSL < float64(above-maintainWithinFt) {
		return wantedFt
	}
	f, drawn := m.boundFor(ctx, state, input)
	if !drawn {
		f, drawn = m.expectedFinal(ctx, state, input)
	}
	if !drawn || !m.waitsAbove(ctx, state, input, f) {
		return wantedFt
	}
	return above
}

// givenBase is the state of an arrival as it will be once the base now being
// given it is, so that the descent said with the base goes all the way down.
func givenBase(state State) State {
	vectoring := Vectoring{}
	if state.Vectoring != nil {
		vectoring = *state.Vectoring
	}
	vectoring.Base = true
	state.Vectoring = &vectoring
	return state
}
