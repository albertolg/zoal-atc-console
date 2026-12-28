package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Two arrivals level with each other and closing.
//
// Neither can be stopped short of the other, and a descent is not offered
// (mayResolveTo), so one of them is climbed a thousand feet (FAA JO 7110.65
// 4-5-1) and given its level back when the traffic is clear.

const (
	// levelWithFt is how near one level two aircraft are to be level with each
	// other, or one aircraft at the level it was given.
	levelWithFt = 100
	// levelFlightFpm is the most a level aircraft climbs or descends.
	levelFlightFpm = 300
	// climbStandsNM is the miles flown at the higher level before the descent
	// from it can start: a wait for the channel, and the encounter.
	climbStandsNM = 8.0
	// climbClearNM is how far every aircraft at the higher level has to be now.
	// Two that are apart along their headings may both be about to turn.
	climbClearNM = 6.0
	// climbAgainAfter is how long an aircraft climbed for level traffic is not
	// climbed for it again, so it is not sent up and down.
	climbAgainAfter = 5 * time.Minute
	// alertSpare is how much further ahead than the other's own controller looks
	// (alertHorizon) this one does, whose picture may be some seconds older.
	alertSpare = 30 * time.Second
)

// climbFromLevel is the level to climb this aircraft to for traffic at its own,
// and whether to.
//
// One of a pair is climbed and never both: which is read off the flight IDs
// alone, so that two positions asked at the same moment, each with its own
// picture, agree. The one with the lower ID keeps its level, as it keeps its
// place in the sequence (oppositeAhead). If the one to climb may not be, nobody
// is, and the traffic is called as it was before.
func (m *Module) climbFromLevel(ctx context.Context, state State, input contract.Input, other otherAircraft) (int, bool) {
	ownship := input.World.Ownship
	assigned, known := m.levelOnRecord(ctx, input)
	if !known || state.Approach != nil || state.Emergency != nil || state.MissedPending || state.WantedFt != 0 ||
		waitingToBeSaid(state, input) || passing(state, input.Station.Facility) ||
		input.Since().Sub(state.ClimbedAt) < climbAgainAfter {
		return 0, false
	}
	if other.Track.FlightID == "" || other.Track.FlightID > input.Flight.ID {
		return 0, false
	}
	near := func(feet float64) bool { return math.Abs(feet-float64(assigned)) <= levelWithFt }
	if !near(ownship.AltitudeFtMSL) || !near(other.Track.AltitudeFtMSL) || !near(other.TargetFt) ||
		math.Abs(other.Track.AltitudeFtMSL-ownship.AltitudeFtMSL) > levelWithFt || math.Abs(other.Track.VerticalSpeedFpm) > levelFlightFpm {
		// More than that apart, the higher of the two may be climbed over the
		// other (resolution), whichever its ID.
		return 0, false
	}
	level := int(math.Ceil((math.Max(float64(assigned), other.TargetFt)+oppositeBaseFt)/1000)) * 1000
	if !m.comesDownFrom(ctx, state, input, level) || !m.skyAhead(ctx, input, level) || !m.climbIsFree(ctx, state, input, level) {
		return 0, false
	}
	for higher := level; higher <= level+highestWaitFt; higher += oppositeBaseFt {
		if !m.comesDownFrom(ctx, state, input, higher) || !m.skyAhead(ctx, input, higher) {
			break
		}
		if !m.levelTaken(ctx, input, higher, climbApartNM) && m.climbIsFree(ctx, state, input, higher) {
			return higher, true
		}
	}
	return level, true
}

// climbOverLevel gives that climb, as an ordinary instruction with the traffic it
// is for.
func (m *Module) climbOverLevel(ctx context.Context, rec *recorder, state State, input contract.Input, other otherAircraft,
	found encounter, where relative) (contract.Outcome, bool, error) {

	level, climbs := m.climbFromLevel(ctx, state, input, other)
	if !climbs {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventSafetyAlert, safetyAlert{
		At: input.Since(), TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()), DistanceNM: found.Miles,
		Kind: alertClimbed, FromLevel: true,
	})
	oweReplacedLevel(rec, state, m.levelAfterClimb(ctx, state, input, level), level)
	parts := append(trafficParts(where, other.Track), assignWords(verbClimb, level, m.airportFor(ctx, input)))
	outcome, err := m.issueAlertLevel(ctx, rec, input, contract.CategoryInstruction, level, true,
		address(input.Flight.Callsign, then(joined(", ", parts...), ".")))
	return outcome, true, err
}

// levelAfterClimb is what an aircraft climbed to level is owed: the level it left,
// or where its final is joined if that is higher. Brought back below that, it
// would only be climbed again (climbToJoin).
func (m *Module) levelAfterClimb(ctx context.Context, state State, input contract.Input, level int) int {
	left, _ := m.levelOnRecord(ctx, input)
	if f, drawn := m.sequencingFinal(ctx, state, input); drawn {
		left = max(left, f.joinAltitude(input.World.Ownship))
	}
	return min(left, level)
}

// otherIsClimbed reports traffic level with this aircraft and closing that is the
// one of the two to climb (climbFromLevel). This one is then not climbed to its
// join either (climbToJoin, vectorToFinal), or both could go up to the same level.
func (m *Module) otherIsClimbed(ctx context.Context, state State, input contract.Input) bool {
	ownship := input.World.Ownship
	target := ownship.HeadedFor(assignedLevel(state))
	planned := m.foresee(ctx, state, input, target)
	level := func(feet float64) bool { return math.Abs(feet-ownship.AltitudeFtMSL) <= 2*levelWithFt }
	return slices.ContainsFunc(m.others(ctx, input), func(other otherAircraft) bool {
		if other.Track.FlightID <= input.Flight.ID || !level(other.Track.AltitudeFtMSL) || !level(other.TargetFt) {
			return false
		}
		_, meets := planned.loses(other, alertHorizon+alertSpare)
		_, straight := lossWith(ownship, target, other, alertHorizon+alertSpare)
		_, unsafe := m.unsafe(ctx, state, input, target, other)
		return meets || straight || unsafe
	})
}

// levelOnRecord is the level this position last gave the aircraft. A heading said
// since leaves none in this position's own state.
func (m *Module) levelOnRecord(ctx context.Context, input contract.Input) (int, bool) {
	if m.levels == nil {
		return 0, false
	}
	given, found, err := m.levels.Assigned(ctx, input.Flight.ID)
	return given.AltitudeFt, err == nil && found && given.AltitudeFt > 0 && given.Station == input.Station.ID
}

// comesDownFrom reports an arrival still to turn onto its final with the miles
// left to be brought back down from a level to where the approach is joined.
func (m *Module) comesDownFrom(ctx context.Context, state State, input contract.Input, level int) bool {
	ownship := input.World.Ownship
	f, drawn := m.sequencingFinal(ctx, state, input)
	if !drawn || f.established(ownship) || f.joining(ownship) {
		return false
	}
	join := float64(f.joinAltitude(ownship))
	miles := f.ownMiles(ownship) - f.glidepathNM(join)
	return join > 0 && miles-climbStandsNM >= (float64(level)-join)/1000*descentMilesPerThousandFt
}

// skyAhead reports that a level is in this position's own airspace, where the
// aircraft is and for as long as the encounter is looked ahead.
func (m *Module) skyAhead(ctx context.Context, input contract.Input, level int) bool {
	ownship := input.World.Ownship
	for _, at := range []time.Duration{0, alertHorizon} {
		point := ownship.Ahead(at)
		if !m.ownSkyAt(ctx, input, point.LatitudeDeg, point.LongitudeDeg, float64(level)) {
			return false
		}
	}
	return true
}

// climbIsFree reports a level nobody else is at or going through near this
// aircraft: not within climbClearNM now, and not predicted to be, whether it
// goes on as it is heading, turns to the heading it was last given, or turns
// down its final.
func (m *Module) climbIsFree(ctx context.Context, state State, input contract.Input, level int) bool {
	ownship := input.World.Ownship
	planned := m.foresee(ctx, state, input, float64(level))
	turned := input.OnHeading(flownHeading(state, input))
	if _, lost := m.conflict(ctx, input, level); lost {
		return false
	}
	if _, lost := m.conflict(ctx, turned, level); lost {
		return false
	}
	position := ownship.Position()
	return !slices.ContainsFunc(m.others(ctx, input), func(other otherAircraft) bool {
		if _, lost := planned.loses(other, checkedAhead.To(ownship, level)); lost {
			return true
		}
		low, high := min(other.Track.AltitudeFtMSL, other.TargetFt), max(other.Track.AltitudeFtMSL, other.TargetFt)
		if other.Track.VerticalSpeedFpm < -levelFlightFpm {
			// Coming down to a level nobody here can be sure of.
			low = 0
		} else if other.Track.VerticalSpeedFpm > levelFlightFpm {
			high = math.Inf(1)
		}
		return low < float64(level)+oppositeBaseFt && high > float64(level)-oppositeBaseFt+levelWithFt &&
			position.DistanceNM(other.Track.Position()) < climbClearNM
	})
}
