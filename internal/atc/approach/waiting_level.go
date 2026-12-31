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
	if state.Emergency != nil || state.Approach != nil || state.Vectoring != nil && state.Vectoring.Base && f.nearBy(input.World.Ownship) ||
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
	return m.freeOfWaiting(ctx, state, input, m.overGroundInThousands(ctx, state, input, m.waitingAbove(ctx, state, input, wantedFt)))
}

// waitingAbove is that for the arrivals to its own final alone.
func (m *Module) waitingAbove(ctx context.Context, state State, input contract.Input, wantedFt int) int {
	above := wantedFt + oppositeBaseFt
	if input.World.Ownship.AltitudeFtMSL < float64(above-maintainWithinFt) {
		return wantedFt
	}
	f, drawn := m.finalAhead(ctx, state, input)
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
// An arrival on its base near the final or with its clearance is kept off nobody's level, and neither is
// one in distress. The one already given a level keeps it.
func (m *Module) freeOfWaiting(ctx context.Context, state State, input contract.Input, levelFt int) int {
	if m.levels == nil || state.Emergency != nil || state.Approach != nil || m.comesDownOnBase(ctx, state, input) {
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

// overGroundInThousands is the level an arrival waits at where the ground, or the sector
// altitude over it, keeps it above the altitude its approach is published to be joined at:
// the next whole thousand where others wait near it. The ground is known in hundreds, and
// one waiting at 10,900 is a thousand feet from nobody at 10,000 or 11,000. On its base an
// arrival comes down as far as the ground allows, and none is climbed for this.
//
// It is measured from the published altitude, because the level an arrival is due
// (interceptAltitude) has the sector altitude in it already.
func (m *Module) overGroundInThousands(ctx context.Context, state State, input contract.Input, groundFt int) int {
	whole := (groundFt + oppositeBaseFt - 1) / oppositeBaseFt * oppositeBaseFt
	if whole == groundFt || float64(whole) > input.World.Ownship.AltitudeFtMSL && !assignedLevelIs(state, whole) ||
		state.Emergency != nil || state.Approach != nil || m.comesDownOnBase(ctx, state, input) ||
		len(m.waitingNear(ctx, input)) == 0 {
		return groundFt
	}
	f, drawn := m.finalAhead(ctx, state, input)
	if !drawn || groundFt <= f.interceptFt+f.parallelFt {
		return groundFt
	}
	return whole
}

// comesDownOnBase reports an arrival on its base and near its final, so on its way down to
// the altitude it joins at. One that was given its base thirty miles beside the final, because
// it was already past where the downwind turns, waits among the others for minutes yet.
func (m *Module) comesDownOnBase(ctx context.Context, state State, input contract.Input) bool {
	if state.Vectoring == nil || !state.Vectoring.Base {
		return false
	}
	f, drawn := m.finalAhead(ctx, state, input)
	return !drawn || f.nearBy(input.World.Ownship)
}

// nearBy reports an aircraft no farther beside the final than it is joined from.
func (f *final) nearBy(ownship contract.AircraftState) bool {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return math.Abs(left) <= interceptLateralNM
}

// finalAhead is the final this aircraft is being taken to, or the one it is to expect.
func (m *Module) finalAhead(ctx context.Context, state State, input contract.Input) (final, bool) {
	if f, drawn := m.boundFor(ctx, state, input); drawn {
		return f, true
	}
	return m.expectedFinal(ctx, state, input)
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
