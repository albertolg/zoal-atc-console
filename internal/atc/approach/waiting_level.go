package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The level an arrival waits at.
//
// Every arrival to a runway is brought down to the one altitude its approach is
// joined at, so those still on their downwinds would be level with the ones turning
// in, and with each other. One that has not been given its base is kept a thousand feet
// above while another to the same runway is low and near (FAA JO 7110.65 5-5-4), and no
// two near each other are brought down to one level, whichever runways and positions
// they have. Each comes down with its base.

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
// a thousand feet above it near one already down, if it is not below that, and then the
// lowest above that nobody else waits at.
func (m *Module) waitingLevel(ctx context.Context, state State, input contract.Input, wantedFt int) int {
	return m.freeOfWaiting(ctx, state, input, m.waitingAbove(ctx, state, input, wantedFt))
}

// waitingAbove is that for the arrivals to its own final alone.
func (m *Module) waitingAbove(ctx context.Context, state State, input contract.Input, wantedFt int) int {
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

const (
	// waitsApartNM is how near another waiting arrival is before this one is kept off its
	// level, and highestWaitFt how far above the level it is due it may be kept.
	waitsApartNM  = 20.0
	highestWaitFt = 3000
	// baseLookFor is how far ahead a base is looked along for somebody it would meet.
	baseLookFor = 90 * time.Second
)

// freeOfWaiting is the lowest level from levelFt up that Approach has given to no other
// arrival near this one, and levelFt itself where there is none this aircraft is still
// above. Where every level is somebody's, it is the one whose holder is farthest away.
// An arrival with its base or its clearance is kept off nobody's level, and neither is
// one in distress. The one already given a level keeps it.
func (m *Module) freeOfWaiting(ctx context.Context, state State, input contract.Input, levelFt int) int {
	if m.levels == nil || state.Emergency != nil || state.Approach != nil || state.Vectoring != nil && state.Vectoring.Base {
		return levelFt
	}
	ownship, waiting := input.World.Ownship, m.waitingNear(ctx, input)
	best, farthest := levelFt, -1.0
	for at := levelFt; at <= levelFt+highestWaitFt && float64(at) <= ownship.AltitudeFtMSL+levelWithFt; at += oppositeBaseFt {
		nearest := math.Inf(1)
		for _, other := range waiting {
			if max(other.feet-at, at-other.feet) < oppositeBaseFt {
				nearest = min(nearest, other.miles)
			}
		}
		if math.IsInf(nearest, 1) {
			return at
		}
		if nearest > farthest {
			best, farthest = at, nearest
		}
	}
	return best
}

// waitingHolder is the level Approach gave another arrival near this one, and how far away it is.
type waitingHolder struct {
	feet  int
	miles float64
}

func (m *Module) waitingNear(ctx context.Context, input contract.Input) []waitingHolder {
	if m.levels == nil {
		return nil
	}
	position := input.World.Ownship.Position()
	var waiting []waitingHolder
	for _, track := range input.World.Tracks {
		miles := position.DistanceNM(track.Position())
		if track.FlightID == "" || track.OnGround || miles >= waitsApartNM {
			continue
		}
		given, found, err := m.levels.Assigned(ctx, track.FlightID)
		if err == nil && found && given.Role == contract.RoleApproach {
			waiting = append(waiting, waitingHolder{given.AltitudeFt, miles})
		}
	}
	return waiting
}

// overGroundInThousands is the level the ground raises a waiting arrival to, groundFt, as
// the next whole thousand where others wait near it. The ground is known in hundreds, and
// one waiting at 10,900 is a thousand feet from nobody at 10,000 or 11,000. On its base an
// arrival comes down as far as the ground allows, and none is climbed for this.
func (m *Module) overGroundInThousands(ctx context.Context, state State, input contract.Input, wantedFt, groundFt int) int {
	whole := (groundFt + oppositeBaseFt - 1) / oppositeBaseFt * oppositeBaseFt
	if groundFt <= wantedFt || whole == groundFt || float64(whole) > input.World.Ownship.AltitudeFtMSL ||
		state.Emergency != nil || state.Approach != nil || state.Vectoring != nil && state.Vectoring.Base ||
		len(m.waitingNear(ctx, input)) == 0 {
		return groundFt
	}
	return whole
}

// baseLeadsInto reports a base that would bring this arrival inside the minima of
// another in the next minute and a half, both flown the way they are going.
func (m *Module) baseLeadsInto(ctx context.Context, state State, input contract.Input, f final) bool {
	turned := input.World.Ownship
	turned.HeadingDeg, turned.GroundTrackKnown = f.baseHeading(turned), false
	along := foreseen{ownship: turned, targetFt: turned.HeadedFor(assignedLevel(state)), final: f, bound: true}
	return slices.ContainsFunc(m.others(ctx, input), func(other otherAircraft) bool {
		_, lost := along.loses(other, baseLookFor)
		return lost
	})
}

// withBase is the state of an arrival as it will be with the vector now being given, so
// that a descent said with a base goes all the way down, and one said with a turn back
// out of the base does not.
func withBase(state State, base bool) State {
	if !base && state.Vectoring == nil {
		return state
	}
	vectoring := Vectoring{}
	if state.Vectoring != nil {
		vectoring = *state.Vectoring
	}
	vectoring.Base = base
	state.Vectoring = &vectoring
	return state
}
