package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The level an approach clearance keeps an aircraft at.
//
// "Maintain niner thousand until established" is an assigned altitude like any
// other: the pilot goes down to it at once, so it is separated from everybody on the
// way there and until the final is joined (FAA JO 7110.65 5-5-4, 5-9-7). It used to be
// looked at against the ground alone, and an aircraft held up over another was sent
// down through it with its clearance.
//
// It is the altitude the final is joined at where that is free. Otherwise it is the
// next thousand feet that is, and where none is, the level the aircraft has: it is
// cleared, and never sent down through somebody.

// levelUntilJoined is the level to keep until established, down from the one the
// aircraft has.
func (m *Module) levelUntilJoined(ctx context.Context, state State, input contract.Input, f final, joinFt int) int {
	has := m.levelToKeep(ctx, state, input)
	turned := input
	turned.World.Ownship.HeadingDeg, turned.World.Ownship.GroundTrackKnown = f.interceptHeading(input.World.Ownship), false
	for level := joinFt; level < has; level = (level/1000 + 1) * 1000 {
		if !m.meetsBeforeJoining(ctx, turned, f, level) && !m.meetsAcross(ctx, turned, f, input.World.Ownship, level) {
			return level
		}
	}
	return max(joinFt, has)
}

// meetsBeforeJoining reports somebody an aircraft pointed at this final would lose
// separation with on the way to a level or a while after. Beside one already on this
// final or a parallel's it is looked at only until it joins its own: two on parallel
// finals are lawfully side by side (5-9-7).
func (m *Module) meetsBeforeJoining(ctx context.Context, turned contract.Input, f final, levelFt int) bool {
	var onFinal, elsewhere []otherAircraft
	for _, other := range m.others(ctx, turned) {
		if m.downFinal(ctx, turned, f, trackState(other.Track), establishedNM, establishedDeg) {
			onFinal = append(onFinal, other)
		} else {
			elsewhere = append(elsewhere, other)
		}
	}
	if _, lost := minima.AtLevel(ctx, turned, levelFt, checkedAhead, func(context.Context, contract.Input) []otherAircraft { return elsewhere }); lost {
		return true
	}
	along := foreseen{ownship: turned.World.Ownship, targetFt: float64(levelFt), final: f, bound: true}
	until := f.timeToJoin(turned.World.Ownship)
	return slices.ContainsFunc(onFinal, func(other otherAircraft) bool {
		_, lost := along.loses(other, until)
		return lost
	})
}

// timeToJoin is how long an aircraft pointed at the final flies to reach it.
func (f *final) timeToJoin(aircraft contract.AircraftState) time.Duration {
	_, left := f.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	across := math.Abs(math.Sin(angleBetween(aircraft.HeadingDeg, f.trueCourse)*math.Pi/180)) * aircraft.GroundspeedKts / 60
	if math.Abs(left) <= establishedNM || across < 0.1 {
		return 0
	}
	return min(time.Duration(math.Abs(left)/across*float64(time.Minute)), longestHorizon)
}

// levelNow is the level the aircraft is flying to: the one this position gave it.
// Where it gave none, it is the altitude flown, or a lower one it is still going down
// to. A level on the shared board above it is its cruise, and is no level to go to now.
func (m *Module) levelNow(ctx context.Context, state State, input contract.Input) int {
	if assigned, known := assignedLevel(state); known {
		return roundHundred(float64(assigned))
	}
	flown := roundHundred(input.World.Ownship.AltitudeFtMSL)
	if standing := roundHundred(m.assignedLevel(ctx, input)); standing > 0 {
		return min(standing, flown)
	}
	return flown
}

// levelToKeep is the level an aircraft cleared for its approach may keep: never above
// the altitude it flies.
func (m *Module) levelToKeep(ctx context.Context, state State, input contract.Input) int {
	return min(m.levelNow(ctx, state, input), roundHundred(input.World.Ownship.AltitudeFtMSL))
}

func roundHundred(feet float64) int { return int(math.Round(feet/100)) * 100 }

// levelUntilFix is the level to keep on an arrival until the fix its clearance names:
// what is published there where it is free, the next thousand feet that is, or the one
// the aircraft has.
func (m *Module) levelUntilFix(ctx context.Context, state State, input contract.Input, publishedFt int) int {
	has := m.levelToKeep(ctx, state, input)
	for level := publishedFt; level < has; level = (level/1000 + 1) * 1000 {
		if _, lost := m.conflict(ctx, input, level); !lost {
			return level
		}
	}
	return max(publishedFt, has)
}
