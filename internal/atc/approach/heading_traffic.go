package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A heading on vectors is looked at for traffic before it is given.
//
// An extension, a correction of the downwind, a base and the way back are each given for this
// arrival's own sake: to lose height, to make room, to come to the final. One that leads
// into somebody is not given while the heading the arrival has does not (FAA JO 7110.65
// 5-5-4): it is asked for again at the next report. That ends of itself (mayKeep).
// Where both lead into somebody another heading is looked for, by the rules of a turn for
// traffic, so that one of a pair is turned and not both. Where there is none the one
// wanted is given, and the pair is worked as any other (keepApart).

const (
	// headingLookFor is how far ahead a heading is looked along for traffic.
	headingLookFor = 2 * time.Minute
	// keptFor is how long after a heading was given it may be kept in place of one
	// that leads into somebody, where it does not lead to the final itself.
	keptFor = 3 * time.Minute
	// keptShortOf is how long before it comes to a final a heading is kept no more:
	// the time to say another and to turn.
	keptShortOf = 45 * time.Second
)

// headingInstead is the heading to give an arrival in place of the one wanted, with what
// it does to its vectors: the same one where nobody is in the way of it. Keep is the
// heading it has, and then nothing is said.
func (m *Module) headingInstead(ctx context.Context, state State, input contract.Input, f final, wanted float64,
	amended vectorsAmended, mayClimb bool) (heading float64, climbTo int, instead vectorsAmended, keep bool) {
	if state.Emergency != nil {
		return wanted, 0, amended, false
	}
	ownship := input.World.Ownship
	planned, others := m.foresee(ctx, state, input, ownship.HeadedFor(assignedLevel(state))), m.others(ctx, input)
	other, leads := planned.into(others, ownship.Vectored(wanted), headingLookFor)
	if !leads {
		return wanted, 0, amended, false
	}
	if m.mayKeep(ctx, state, input, f, amended.Again) {
		if _, leads = planned.into(others, ownship.Straight(), headingLookFor); !leads {
			return 0, 0, vectorsAmended{}, true
		}
	}
	if mayClimb {
		if level := m.climbAlong(ctx, state, input, wanted); level > 0 {
			return wanted, level, amended, false
		}
	}
	reason := mayNotTurnAway(state, input)
	if (reason == "" || reason == notTurnedLately) && m.notTheOneToTurn(ctx, input, f, other) == "" {
		if clear, _, found := m.headingClear(ctx, state, input, f, other); found {
			return clear, 0, vectorsAmended{Away: other.Track.ID, At: input.Since()}, false
		}
	}
	return wanted, 0, amended, false
}

// firstInstead is headingInstead for the first vector to the final, with the track it is
// turned clear of where it is another heading. An arrival already flying down the final
// or a parallel's, as one is that was unable to fly the approach (unableApproach), is left
// on it while nobody is in its way, no nearer the runway than the final can be joined.
func (m *Module) firstInstead(ctx context.Context, state State, input contract.Input, f final, wanted float64) (heading float64, away string, keep bool) {
	ownship := input.World.Ownship
	state.Vectoring = &Vectoring{Runway: f.runway, Ident: f.procedure.Ident}
	heading, _, amended, keep := m.headingInstead(ctx, state, input, f, wanted, vectorsAmended{}, false)
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); !keep && outbound > f.leastGate(ownship) &&
		m.downFinal(ctx, input, f, ownship, downFinalNM, downFinalDeg) {
		planned, others := m.foresee(ctx, state, input, ownship.HeadedFor(assignedLevel(state))), m.others(ctx, input)
		_, wantedLeads := planned.into(others, ownship.Vectored(wanted), headingLookFor)
		_, leads := planned.into(others, ownship.Straight(), headingLookFor)
		keep = wantedLeads && !leads
	}
	return heading, amended.Away, keep
}

// climbAlong is the level to climb an arrival to so that the heading it is about to be
// given keeps it clear of everybody, by the rules of a climb for traffic at its own level
// (climbFromLevel), and zero where there is none. It is climbed once until it has been
// given back what it left.
func (m *Module) climbAlong(ctx context.Context, state State, input contract.Input, heading float64) int {
	ownship := input.World.Ownship
	from, known := m.levelOnRecord(ctx, input)
	if !known || state.WantedFt != 0 || waitingToBeSaid(state, input) || ownship.AltitudeFtMSL > float64(from+levelBandFt) ||
		input.Since().Sub(state.ClimbedAt) < climbAgainAfter {
		return 0
	}
	path, others := ownship.Vectored(heading), m.others(ctx, input)
	// Where it will be by then: an extension makes miles to come down in.
	there, then := path(headingLookFor), input
	then.World.Ownship.LatitudeDeg, then.World.Ownship.LongitudeDeg = there.LatitudeDeg, there.LongitudeDeg
	then.World.Ownship.HeadingDeg, then.World.Ownship.GroundTrackDeg = heading, heading
	for level := (from/1000 + 1) * 1000; level <= from+highestWaitFt; level += oppositeBaseFt {
		if !m.comesDownFrom(ctx, state, then, level) || !m.skyAhead(ctx, input, level) || !m.skyAhead(ctx, then, level) {
			return 0
		}
		planned := m.foresee(ctx, state, input, float64(level))
		if _, leads := planned.into(others, path, headingLookFor); !leads && !m.levelUnsure(ctx, input, level) {
			return level
		}
	}
	return 0
}

// levelUnsure reports another aircraft near this one climbing or descending that may come
// through a level, whatever level it was given.
func (m *Module) levelUnsure(ctx context.Context, input contract.Input, level int) bool {
	position := input.World.Ownship.Position()
	return slices.ContainsFunc(m.others(ctx, input), func(other otherAircraft) bool {
		above := other.Track.AltitudeFtMSL - float64(level)
		return position.DistanceNM(other.Track.Position()) < climbClearNM &&
			(math.Abs(above) < oppositeBaseFt-levelWithFt || above > 0 && other.Track.VerticalSpeedFpm < -levelFlightFpm ||
				above < 0 && other.Track.VerticalSpeedFpm > levelFlightFpm)
	})
}

// mayKeep reports an arrival that can be left on the heading it has: for keptFor from
// when that was given, and as long as it leads to the final where the one wanted is not
// the way back to it. Never up to a final it is not turned onto.
func (m *Module) mayKeep(ctx context.Context, state State, input contract.Input, f final, wayBack bool) bool {
	ownship := input.World.Ownship
	if f.comesToFinal(ownship.Straight(), m.finalsBeside(ctx, input, f), keptShortOf) {
		return false
	}
	if !wayBack && f.leadsToFinal(ownship) {
		return true
	}
	return state.Assigned != nil && !state.Assigned.At.IsZero() && input.Since().Sub(state.Assigned.At) < keptFor
}

// into is the first of others that a path does not keep the terminal minima from.
func (p *foreseen) into(others []otherAircraft, path contract.Path, horizon time.Duration) (otherAircraft, bool) {
	for _, other := range others {
		if !p.clearOf([]otherAircraft{other}, path, horizon) {
			return other, true
		}
	}
	return otherAircraft{}, false
}

// assignLooked is assignHeading for a heading that is looked at for traffic. Kept is an
// arrival left on the heading it has, with nothing said.
func (m *Module) assignLooked(ctx context.Context, rec *recorder, state State, input contract.Input, f final, wanted float64,
	amended vectorsAmended, preface ...contract.Words) (outcome contract.Outcome, said, kept bool, err error) {
	heading, climbTo, amended, keep := m.headingInstead(ctx, state, input, f, wanted, amended, true)
	if keep {
		return contract.Outcome{}, false, true, nil
	}
	if amended.Away != "" {
		// It is said with the heading it goes with.
		preface = nil
	}
	outcome, said, err = m.assignHeadingClimbing(ctx, rec, state, input, f, heading, climbTo, amended, preface...)
	return outcome, said, false, err
}
