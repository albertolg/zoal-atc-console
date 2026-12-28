package center

import (
	"context"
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
		others[index].TargetFt = trending(others[index].Track, others[index].TargetFt)
	}
	return others
}

// trendingFpm is the rate of climb or descent at which another aircraft is
// changing level rather than holding one: well outside what a level aircraft's
// Mode C wanders by.
const trendingFpm = 500.0

// trending is where another aircraft is going, read from what it is doing. A
// level recorded for it that lies the way it is moving stands. Otherwise an
// aircraft climbing or descending is taken to keep going for the alert horizon.
// Treating it as level at each report would make the predicted encounter come
// and go as it passes each altitude, and the resolution with it.
func trending(track contract.Track, targetFt float64) float64 {
	rate := track.VerticalSpeedFpm
	if math.Abs(rate) < trendingFpm {
		return targetFt
	}
	if (rate > 0 && targetFt > track.AltitudeFtMSL+100) || (rate < 0 && targetFt < track.AltitudeFtMSL-100) {
		return targetFt
	}
	return max(track.AltitudeFtMSL+rate*alertHorizon.Minutes(), 0)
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
func (m *Module) conflict(ctx context.Context, input contract.Input, targetFt int) (encounter, bool) {
	return minima.AtLevel(ctx, input, targetFt, checkedAhead, m.others)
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
// the pair, or the traffic is called. One of each per encounter.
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
	for found, urgent := range encounters.Due(input, target, others, told) {
		other := found.Other
		where := see(ownship, other.Track.LatitudeDeg, other.Track.LongitudeDeg)
		resolution, verb := m.resolution(ctx, state, input, found)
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
func (m *Module) resolution(ctx context.Context, state State, input contract.Input, found encounter) (int, levelVerb) {
	ownship := input.World.Ownship
	climbing := found.FeetAt < ownship.AltitudeFtMSL-100
	level, grounded := m.resolved(ctx, state, input, found, climbing)
	if grounded {
		level, _ = m.resolved(ctx, state, input, found, true)
	}
	if level == 0 {
		return 0, verbMaintain
	}
	// Said as a climb or a descent from where the aircraft is, not from the
	// traffic: an aircraft climbing in trail is stopped below its leader with a
	// climb, not told to descend.
	return level, verbTo(level, ownship.AltitudeFtMSL)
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
