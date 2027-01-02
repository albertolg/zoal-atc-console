package center

import (
	"context"
	"iter"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Radar separation an en route controller applies (FAA JO 7110.65).
const (
	// enrouteMinimumNM is 5-5-4's minimum below FL600.
	enrouteMinimumNM = 5.0
	// levelledHorizon is how long an assignment is checked past the moment the
	// aircraft reaches the level: the conflict that matters most is the one
	// with somebody already sitting there.
	levelledHorizon = 4 * time.Minute
	// longestHorizon bounds the prediction: straight lines stop meaning much
	// after this.
	longestHorizon = 25 * time.Minute
	// alertHorizon is how close in time a predicted loss has to be before this
	// position acts on it rather than leave it to the next assignment.
	alertHorizon = 2 * time.Minute
	// sampleEvery is how finely a climb through another aircraft's level is stepped.
	sampleEvery = 10 * time.Second
	// alertHold is how long what an alert said stands before the encounter may
	// be called over. Two aircraft stopped short of each other each look clear
	// because of the other's stop; let go at once, both set off again.
	alertHold = time.Minute
	// trafficConsideredNM is how far away another aircraft can be and still be
	// worth projecting: two airliners closing head-on cover this in five
	// minutes.
	trafficConsideredNM = 80.0
	// levelLifetime is how long an assigned level stands in the shared record
	// without being assigned again: a cruise, not a turn.
	levelLifetime = 3 * time.Hour
)

// otherAircraft is another aircraft as separation sees it: where it is, where
// it is going, and the level it is going to.
type otherAircraft = contract.OtherAircraft

// others is every aircraft near enough to matter, with the level each has
// been assigned by whichever position gave it one.
func (m *Module) others(ctx context.Context, input contract.Input) []otherAircraft {
	others := contract.OthersAirborne(ctx, m.levels, input, func(track contract.Track) bool {
		return see(input.World.Ownship, track.LatitudeDeg, track.LongitudeDeg).distanceNM <= trafficConsideredNM
	})
	for index := range others {
		others[index].TargetFt = trending(others[index])
	}
	return others
}

// trendingFpm is the rate of climb or descent at which another aircraft is
// changing level rather than holding one: well outside what a level aircraft's
// Mode C wanders by.
const trendingFpm = 500.0

// trending is where another aircraft is going, read from what it is doing. A
// level recorded for it that lies the way it is moving stands, until it is past it
// by more than an aircraft at a level may read (atLevelFt): one about to level off
// still has a rate, and is not going on through. Otherwise an aircraft climbing or
// descending is taken to keep going for the alert horizon. Treating it as level at
// each report would make the predicted encounter come and go as it passes each
// altitude, and the resolution with it.
func trending(other otherAircraft) float64 {
	rate, altitude := other.Track.VerticalSpeedFpm, other.Track.AltitudeFtMSL
	if math.Abs(rate) < trendingFpm {
		return other.TargetFt
	}
	if other.LevelKnown && ((rate > 0 && altitude <= other.TargetFt+atLevelFt) ||
		(rate < 0 && altitude >= other.TargetFt-atLevelFt)) {
		return other.TargetFt
	}
	return max(altitude+rate*alertHorizon.Minutes(), 0)
}

// encounter is the first predicted loss of separation between this aircraft,
// flying to a level, and another one.
type encounter = contract.Encounter

// checkedAhead is how far ahead a level is checked before it is given.
var checkedAhead = contract.LevelHorizon{Levelled: levelledHorizon, Longest: longestHorizon}

// encounters is what this position looks for on a position report: unsafe
// proximity, which is what an alert is for (2-1-6), and otherwise a loss of its
// minima inside the alert horizon.
var encounters = contract.EncounterWatch{Danger: contract.EnRouteProximity, Minima: minima, Within: alertHorizon}

// minima is the separation this position applies (5-5-4).
var minima = contract.Separation{LateralNM: enrouteMinimumNM}

// due is each encounter there is something new to do about: those encounters.Due names,
// and then a loss half of alertHorizon away or less with an aircraft this position works
// too and was to move instead.
//
// Of two aircraft it works it moves one (contract.OtherAircraft.WorkedInstead). That one
// may have no separated level to go to, or have been moved for this traffic already, and
// the other was then never looked at. A level given to the first is on record at once and
// ends the predicted loss, so a loss still coming here is one it could not be moved out of.
func due(input contract.Input, targetFt float64, others []otherAircraft, told contract.EncountersTold) iter.Seq2[encounter, bool] {
	return func(yield func(encounter, bool) bool) {
		for found, urgent := range encounters.Due(input, targetFt, others, told) {
			if !yield(found, urgent) {
				return
			}
		}
		for _, other := range others {
			if slices.Contains(told.All, other.Track.ID) || !other.WorkedInstead(input) {
				continue
			}
			if found, lost := approaching(input.World.Ownship, targetFt, other, alertHorizon/2); lost && !yield(found, false) {
				return
			}
		}
	}
}

// approaching is lossWith without its rule for two in trail, which compares the levels they
// will end at however far apart in height they are now.
func approaching(ownship contract.AircraftState, targetFt float64, other otherAircraft, horizon time.Duration) (encounter, bool) {
	loss, lost := minima.LossBetween(
		contract.Projected{FromFt: ownship.AltitudeFtMSL, TargetFt: targetFt, Path: ownship.Straight()},
		contract.Projected{FromFt: other.Track.AltitudeFtMSL, TargetFt: other.TargetFt, Path: other.Track.Straight()}, horizon)
	return other.EncounterWith(loss), lost
}

// lossWith predicts whether this aircraft flying toward targetFt loses
// separation with another inside the horizon (5-5-4, 4-5-1).
//
// Both fly straight at their present speed and track, and each changes level
// toward the one it has been assigned. A moment where the two are inside both
// minima is a loss, unless they are already moving apart vertically: an
// aircraft leaving a level it shares with somebody is not refused the level
// that separates it.
func lossWith(ownship contract.AircraftState, targetFt float64, other otherAircraft, horizon time.Duration) (encounter, bool) {
	return minima.With(ownship, targetFt, other, horizon)
}

// conflict is the first aircraft a level would lose separation with.
//
// AtLevel lets a moment pass at which the two are moving apart vertically, which
// is how an aircraft leaves a level it shares. An aircraft climbing through the
// traffic's level is moving apart as soon as it is above it, so that is looked for
// as well (climbedThrough).
func (m *Module) conflict(ctx context.Context, input contract.Input, targetFt int) (encounter, bool) {
	if found, lost := minima.AtLevel(ctx, input, targetFt, checkedAhead, m.others); lost {
		return found, true
	}
	return m.climbedThrough(ctx, input, float64(targetFt))
}

// climbedThrough is the first aircraft whose level this one would go through, up or
// down, and come inside both minima of on the way (FAA JO 7110.65 5-5-4, 4-5-1).
func (m *Module) climbedThrough(ctx context.Context, input contract.Input, targetFt float64) (encounter, bool) {
	ownship := input.World.Ownship
	if !ownship.InFlight() {
		return encounter{}, false
	}
	horizon := checkedAhead.To(ownship, int(targetFt))
	for _, other := range m.others(ctx, input) {
		var first encounter
		within, through := false, false
		for elapsed := time.Duration(0); elapsed <= horizon; elapsed += sampleEvery {
			if !within {
				first, within = insideMinima(ownship, targetFt, other, elapsed)
			}
			through = through || otherSide(ownship, targetFt, other, elapsed)
			if within && through {
				return first, true
			}
		}
	}
	return encounter{}, false
}

// otherSide reports an aircraft above another now and under it after a while, or
// the other way round.
func otherSide(ownship contract.AircraftState, targetFt float64, other otherAircraft, elapsed time.Duration) bool {
	now := ownship.AltitudeFtMSL - other.Track.AltitudeFtMSL
	then := contract.LevelAfter(ownship.AltitudeFtMSL, targetFt, elapsed) -
		contract.LevelAfter(other.Track.AltitudeFtMSL, other.TargetFt, elapsed)
	return now*then < 0
}

// insideMinima is the encounter with another aircraft after a while, where the two
// are inside both minima by then, each flying straight.
func insideMinima(ownship contract.AircraftState, targetFt float64, other otherAircraft, elapsed time.Duration) (encounter, bool) {
	own := contract.LevelAfter(ownship.AltitudeFtMSL, targetFt, elapsed)
	theirs := contract.LevelAfter(other.Track.AltitudeFtMSL, other.TargetFt, elapsed)
	if math.Abs(own-theirs) >= contract.VerticalMinimumFt(own, theirs) {
		return encounter{}, false
	}
	place := ownship.Ahead(elapsed)
	miles := place.DistanceNM(other.Track.Straight()(elapsed))
	return encounter{Other: other, After: elapsed, Miles: miles, FeetAt: theirs}, miles < enrouteMinimumNM
}

// clearLevel is the level this position can give: the one asked for if it is
// separated, and otherwise the nearest to it on the way there that is (4-5-1,
// 5-5-4), keeping to the levels for the direction of flight (4-5-2) and, coming
// down off a published route, above the ground (terrain.go). It reports the
// level and what keeps the one asked for from being given; a level of zero is
// none at all.
func (m *Module) clearLevel(ctx context.Context, state State, input contract.Input, wantedFt int) (int, heldBy) {
	held := heldByTerrain
	floor := m.groundFloor(ctx, state, input, wantedFt)
	if floor == 0 {
		if _, lost := m.conflict(ctx, input, wantedFt); !lost {
			return wantedFt, heldByNothing
		}
		held = heldByTraffic
	}
	ownship := input.World.Ownship
	course := m.courseOfFlight(ctx, input)
	step := -1000
	if float64(wantedFt) < ownship.AltitudeFtMSL {
		step = 1000
	}
	for level := wantedFt + step; ; level += step {
		if (step < 0 && float64(level) <= ownship.AltitudeFtMSL) ||
			(step > 0 && float64(level) >= ownship.AltitudeFtMSL) {
			return 0, held
		}
		if level < floor || wrongDirection(level, course) {
			continue
		}
		if _, elsewhere := m.elsewhere(ctx, input, level); elsewhere {
			continue
		}
		if _, lost := m.conflict(ctx, input, level); !lost {
			return level, held
		}
	}
}

// recordLevels writes every level this outcome assigned into the shared record
// every other position separates from.
func (m *Module) recordLevels(ctx context.Context, input contract.Input, outcome contract.Outcome) {
	if m.levels == nil {
		return
	}
	m.takeLevelOver(ctx, input, outcome)
	for _, event := range outcome.Events {
		if event.Kind != eventAltitudeIssued {
			continue
		}
		payload, err := contract.DecodeEvent[altitudeIssued](contract.RoleCenter, event)
		if err != nil {
			continue
		}
		contract.RecordLevel(ctx, m.levels, input, contract.RoleCenter, payload.Assignment.AltitudeFt, levelLifetime)
	}
}

// takeLevelOver puts this position's name on the level an aircraft came with, once it
// has called here and been identified. Another position with an aircraft converging on
// it reads there who is to move it (contract.OtherAircraft.TheirsFirst).
func (m *Module) takeLevelOver(ctx context.Context, input contract.Input, outcome contract.Outcome) {
	contact := func(event contract.DomainEvent) bool { return event.Kind == eventRadarContact }
	if !input.OnFrequency() || !slices.ContainsFunc(outcome.Events, contact) {
		return
	}
	standing, found, err := m.levels.Assigned(ctx, input.Flight.ID)
	if err != nil || !found || standing.Station == input.Station.ID {
		return
	}
	contract.RecordLevel(ctx, m.levels, input, contract.RoleCenter, standing.AltitudeFt, levelLifetime)
}

// owedLevel climbs, or descends, an aircraft to the level traffic or high
// ground kept it from, once it is clear of either, without the pilot having to
// ask again.
func (m *Module) owedLevel(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	wanted := state.WantedFt
	if _, off := m.deviating(ctx, state, input); off {
		// Not while the aircraft is off its level: the level comes back to an
		// aircraft whose altitude this position knows.
		return contract.Outcome{}, false, nil
	}
	if len(state.AlertedTracks) > 0 {
		// An encounter still open: the level comes back when it is over.
		return contract.Outcome{}, false, nil
	}
	if wanted == 0 || state.IdentifiedBy != input.Station.ID || state.handedOnBy(input.Station.ID) {
		return contract.Outcome{}, false, nil
	}
	if state.Assigned != nil && state.Assigned.AltitudeFt == wanted {
		return contract.Outcome{}, false, nil
	}
	if !state.WantedOverGround && wrongDirection(wanted, m.courseOfFlight(ctx, input)) {
		// The rest of a descent was decided when the first of it was given: an
		// arrival is not held to the levels for its direction (4-5-3).
		return contract.Outcome{}, false, nil
	}
	if _, elsewhere := m.elsewhere(ctx, input, wanted); elsewhere {
		return contract.Outcome{}, false, nil
	}
	if _, lost := m.conflict(ctx, input, wanted); lost {
		return contract.Outcome{}, false, nil
	}
	if m.groundFloor(ctx, state, input, wanted) > 0 {
		return contract.Outcome{}, false, nil
	}
	climbing := float64(wanted) > input.World.Ownship.AltitudeFtMSL
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: wanted, Lowered: !climbing,
		Phrase: contract.PhraseOf(altitudeWords(input.Flight.Callsign, wanted, climbing, input.Station.Standard())),
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input),
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// safetyAlert keeps an aircraft this position is working from losing separation
// inside two minutes, with a level that resolves it where there is one. It is
// FAA JO 7110.65 2-1-6's "traffic alert ... immediately" only for unsafe
// proximity. Any other loss is prevented with an ordinary instruction to one of
// the pair (due), or the traffic is called. One of each per encounter.
func (m *Module) safetyAlert(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	ownship := input.World.Ownship
	if !ownship.InFlight() {
		return contract.Outcome{}, false, nil
	}
	target := ownship.AltitudeFtMSL
	_, off := m.deviating(ctx, state, input)
	switch {
	case off:
		// Off its level: project it from where it is, not toward the level this
		// position believes it is going to.
	case state.DescendVia && state.DescendViaFt > 0:
		// Descending via the arrival: where it is going is the bottom of it,
		// not a level assigned before the arrival replaced it.
		target = float64(state.DescendViaFt)
	default:
		if assigned := m.standing(ctx, state, input); assigned != nil {
			target = float64(assigned.AltitudeFt)
		}
	}
	others := m.others(ctx, input)
	if !state.holdsForTraffic(input.Since()) {
		over := contract.EncounterOverAt(target, state.WantedFt)
		if state.ViaSuspended && state.DescendViaFt > 0 {
			// Stopped off a published descent, it is owed the rest of that.
			over = float64(state.DescendViaFt)
		}
		alertsEnded(rec, state, ownship, over, others)
	}
	told := contract.EncountersTold{Urgent: state.UrgentTracks, All: state.AlertedTracks}
	for found, urgent := range due(input, target, others, told) {
		other := found.Other
		where := see(ownship, other.Track.LatitudeDeg, other.Track.LongitudeDeg)
		resolution, verb := m.resolution(ctx, state, input, found, urgent)
		event := safetyAlert{TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()),
			DistanceNM: found.Miles, Planned: !urgent, At: input.Since()}
		if resolution == 0 && urgent {
			rec.Add(eventSafetyAlert, event)
			outcome, err := rec.speak(input, contract.CategorySafetyAlert,
				safetyAlertWords(input.Flight.Callsign, where, other.Track, 0, verb, input.Station.Standard()))
			return outcome, true, err
		}
		if resolution == 0 {
			// Nothing to keep them apart with yet: the traffic is called, once,
			// and every report looks for a level again.
			if state.Called(other.Track.ID) {
				continue
			}
			rec.Add(eventTrafficCalled, trafficCalled{TrackID: other.Track.ID, Clock: where.clock, DistanceNM: where.distanceNM})
			outcome, err := rec.speak(input, contract.CategoryAdvisory, trafficWords(input.Flight.Callsign, where, other.Track))
			return outcome, true, err
		}
		rec.Add(eventSafetyAlert, event)
		category := contract.CategorySafetyAlert
		text := safetyAlertWords(input.Flight.Callsign, where, other.Track, resolution, verb, input.Station.Standard())
		if !urgent {
			category = contract.CategoryInstruction
			text = address(input.Flight.Callsign, then(joined(", ", append(trafficParts(where, other.Track),
				assignWords(verb, resolution, input.Station.Standard()))...), "."))
		}
		// The level the aircraft was going to is owed to it once the traffic is
		// clear, because a resolution is for one encounter. An arrival
		// descending via its procedure is given the procedure back instead.
		if !state.DescendVia {
			replaced := m.assignedAltitude(ctx, state, input)
			if replaced > 0 && replaced != resolution && state.WantedFt == 0 {
				rec.Add(eventLevelOwed, levelOwed{AltitudeFt: replaced})
			}
		}
		// What is read back, reminded and corrected is the instruction alone.
		// Repeating the alert would repeat a traffic position that is out of
		// date.
		assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: resolution,
			Phrase: contract.PhraseOf(address(input.Flight.Callsign, then(assignWords(verb, resolution, input.Station.Standard()), ".")))}
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
		outcome, err := rec.instruct(input, category, text, assignment.elements(input),
			readbacks.Arm(assignment.ID, input.Since()))
		return contract.Separating(outcome), true, err
	}
	return contract.Outcome{}, false, nil
}

// alertsEnded closes every encounter this aircraft was alerted about that is
// over: the other aircraft gone from the picture, or no longer predicted to
// lose separation over twice the alert horizon. The same aircraft converging
// again later can then be alerted on.
func alertsEnded(rec *recorder, state State, ownship contract.AircraftState, target float64, others []otherAircraft) {
	for _, trackID := range state.AlertedTracks {
		over := true
		for _, other := range others {
			if other.Track.ID != trackID {
				continue
			}
			_, lost := lossWith(ownship, target, other, 2*alertHorizon)
			over = !lost
		}
		if over {
			rec.Add(eventAlertEnded, alertEnded{TrackID: trackID})
		}
	}
}

// holdsForTraffic is an aircraft told to do something about traffic less than
// alertHold ago.
func (s *State) holdsForTraffic(now time.Time) bool {
	return len(s.AlertedTracks) > 0 && now.Sub(s.AlertedAt) < alertHold
}

func alerted(state State, trackID string) bool {
	return slices.Contains(state.AlertedTracks, trackID)
}

// resolution is the level that takes this aircraft away from the traffic: below
// it when the traffic is above or level, above it when it is below, the nearest
// one that is separated from everybody and right for the direction of flight.
// It comes with what the aircraft has to do to be there: climb, descend, or,
// where it is there already, maintain it (FAA JO 7110.65 4-5-7).
//
// Where the way down is into the ground it is above the traffic instead: this
// position is responsible for the minimum altitude of an aircraft off its
// published route (terrain.go).
//
// Traffic that is not urgent is not got out of the way of by going where it is going
// (inItsWay).
func (m *Module) resolution(ctx context.Context, state State, input contract.Input, found encounter, urgent bool) (int, levelVerb) {
	ownship := input.World.Ownship
	climbing := found.FeetAt < ownship.AltitudeFtMSL-100
	level, grounded := m.resolved(ctx, state, input, found, climbing)
	if grounded {
		level, _ = m.resolved(ctx, state, input, found, true)
	}
	if level == 0 || (!urgent && inItsWay(input, found, level)) {
		return 0, verbMaintain
	}
	// Said as a climb or a descent from where the aircraft is, not from the
	// traffic: an aircraft climbing in trail is stopped below its leader with a
	// climb, not told to descend.
	return level, verbTo(level, ownship.AltitudeFtMSL)
}

// inItsWay reports a level on the side of the traffic that the traffic is itself going to,
// so that it has yet to come through it. An aircraft sent there is clear only as long as the
// two fly the straight lines it was checked on.
//
// It counts where this position works the traffic too, and so can stop it instead: no level
// is given then, and the traffic is asked when half of alertHorizon is left (due). With a
// quarter left it was not stopped, and any level that is clear is given.
func inItsWay(input contract.Input, found encounter, levelFt int) bool {
	other, level := found.Other, float64(levelFt)
	if other.Station == "" || other.Station != input.Station.ID || found.After <= alertHorizon/4 {
		return false
	}
	minimum := contract.VerticalMinimumFt(level, other.TargetFt)
	if level > found.FeetAt {
		return other.TargetFt > level-minimum
	}
	return other.TargetFt < level+minimum
}

// resolved is the nearest level to the traffic one way from it, or zero where
// there is none, and whether it was the ground that ended the search.
func (m *Module) resolved(ctx context.Context, state State, input contract.Input, found encounter, climbing bool) (levelFt int, grounded bool) {
	course := m.courseOfFlight(ctx, input)
	minimum := contract.VerticalMinimumFt(input.World.Ownship.AltitudeFtMSL, found.FeetAt)
	level, step := int(math.Floor((found.FeetAt-minimum)/1000))*1000, -1000
	if climbing {
		level, step = int(math.Ceil((found.FeetAt+minimum)/1000))*1000, 1000
	}
	for tries := 0; tries < 4 && level > 0; tries++ {
		if !wrongDirection(level, course) {
			if _, elsewhere := m.elsewhere(ctx, input, level); !elsewhere {
				if _, lost := m.conflict(ctx, input, level); !lost {
					if m.groundFloor(ctx, state, input, level) > 0 {
						// And so is everything under it.
						return 0, true
					}
					return level, false
				}
			}
		}
		level += step
	}
	return 0, false
}

// atLevelFt is how near a level an aircraft's Mode C has to be for it to be
// at that level: the tolerance 7110.65 5-2-15 validates a readout by.
const atLevelFt = 300.0

// verbTo is what an aircraft at altitudeFt is told to do to be at a level.
func verbTo(levelFt int, altitudeFt float64) levelVerb {
	switch {
	case math.Abs(float64(levelFt)-altitudeFt) < atLevelFt:
		return verbMaintain
	case float64(levelFt) > altitudeFt:
		return verbClimb
	}
	return verbDescend
}
