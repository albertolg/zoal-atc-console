package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Radar separation a terminal controller applies (FAA JO 7110.65).
const (
	// terminalMinimumNM is 5-5-4's minimum within 40 miles of the antenna and
	// below FL180, which is the airspace this position works.
	terminalMinimumNM = 3.0
	// levelledHorizon is how long a level is checked past the moment it is
	// reached, and longestHorizon bounds the straight-line prediction.
	levelledHorizon = 3 * time.Minute
	longestHorizon  = 15 * time.Minute
	// alertHorizon is how close in time a predicted loss has to be to be a
	// safety alert (2-1-6) rather than something the next level avoids.
	alertHorizon = 2 * time.Minute
	// separationConsideredNM is how far away another aircraft can be and still
	// be projected.
	separationConsideredNM = 40.0
	// levelLifetime is how long an assigned level stands in the shared record
	// without being assigned again.
	levelLifetime = 3 * time.Hour
)

// otherAircraft is another aircraft as separation sees it, with the level it
// has been assigned where any position recorded one.
//
// Every aircraft is a participant: a real pilot or one the console flies
// (docs/architecture/traffic.md, decided 26 November), so every pair gets the
// terminal minima and each aircraft is projected along its own track.
type otherAircraft = contract.OtherAircraft

func (m *Module) others(ctx context.Context, input contract.Input) []otherAircraft {
	return contract.OthersAirborne(ctx, m.levels, input, func(track contract.Track) bool {
		return see(input.World.Ownship, track.LatitudeDeg, track.LongitudeDeg).DistanceNM <= separationConsideredNM
	})
}

type encounter = contract.Encounter

// checkedAhead is how far ahead a level is checked before it is given.
var checkedAhead = contract.LevelHorizon{Levelled: levelledHorizon, Longest: longestHorizon}

// minima is the separation this position applies (5-5-4).
var minima = contract.Separation{LateralNM: terminalMinimumNM}

// lossWith predicts whether this aircraft flying toward targetFt loses
// separation with another inside the horizon (5-5-4, 4-5-1). Both fly straight
// at their present speed and track, each changing level toward its own
// assigned one; a moment inside both minima is a loss unless the two are
// moving apart vertically.
func lossWith(ownship contract.AircraftState, targetFt float64, other otherAircraft, horizon time.Duration) (encounter, bool) {
	return minima.With(ownship, targetFt, other, horizon)
}

// conflict is the first aircraft a level would lose separation with, checked
// until the level is reached and a few minutes beyond.
func (m *Module) conflict(ctx context.Context, input contract.Input, targetFt int) (encounter, bool) {
	return minima.AtLevel(ctx, input, targetFt, checkedAhead, m.others)
}

// partWayMarginFt is how far beyond the aircraft a part-way level has to be.
// A level a few hundred feet from an aircraft climbing or descending at two
// thousand feet a minute is one it goes through while the instruction is
// still being spoken. Into Punta Cana Center gave ACA252 flight level three
// seven zero passing three seven two, and then asked it to verify the level it
// had been through before it heard it (Center C89). A level inside the margin
// is no level, and the whole of it is owed.
const partWayMarginFt = 1000

// clearLevel is the level this position can give: the one wanted if it is
// separated, and otherwise the nearest to it on the way there that is. In the
// terminal area a radar controller assigns any thousand feet (4-5-2 does not
// bind an altitude it assigns). A level of zero is none at all.
func (m *Module) clearLevel(ctx context.Context, input contract.Input, wantedFt int) (int, bool) {
	if _, lost := m.conflict(ctx, input, wantedFt); !lost {
		return wantedFt, true
	}
	ownship := input.World.Ownship
	step := -1000
	if float64(wantedFt) < ownship.AltitudeFtMSL {
		step = 1000
	}
	for level := (wantedFt/1000)*1000 + step; ; level += step {
		if (step < 0 && float64(level) < ownship.AltitudeFtMSL+partWayMarginFt) ||
			(step > 0 && float64(level) > ownship.AltitudeFtMSL-partWayMarginFt) {
			return 0, false
		}
		if !m.levelIsMine() {
			continue
		}
		if _, lost := m.conflict(ctx, input, level); !lost {
			return level, false
		}
	}
}

// alertsEnded closes every encounter this aircraft was alerted about that is
// over: the other aircraft gone from the picture, or no longer predicted to
// lose separation over twice the alert horizon. Without it an encounter was
// remembered for the rest of the flight, and the same aircraft converging
// again later was never alerted on.
func alertsEnded(rec *recorder, state State, ahead foreseen, others []otherAircraft) {
	for _, trackID := range state.AlertedTracks {
		over := true
		for _, other := range others {
			if other.Track.ID != trackID {
				continue
			}
			_, lost := lossWith(ahead.ownship, ahead.targetFt, other, 2*alertHorizon)
			_, planned := ahead.loses(other, 2*alertHorizon)
			over = !lost && !planned
		}
		if over {
			rec.Add(eventAlertEnded, alertEnded{TrackID: trackID})
		}
	}
}

// oweReplacedLevel records the level a resolution replaces as owed, where the
// aircraft had one, it differs, and nothing is owed already.
func oweReplacedLevel(rec *recorder, state State, replaced, resolution int) {
	if replaced <= 0 || replaced == resolution || state.WantedFt != 0 {
		return
	}
	rec.Add(eventLevelOwed, levelOwed{AltitudeFt: replaced})
}

func alerted(state State, trackID string) bool {
	return slices.Contains(state.AlertedTracks, trackID)
}

// resolution is the nearest separated level away from the traffic: below it
// when it is above or level, above it when it is below.
func (m *Module) resolution(ctx context.Context, input contract.Input, found encounter) (int, bool) {
	ownship := input.World.Ownship
	climbing := found.FeetAt < ownship.AltitudeFtMSL-100
	minimum := contract.VerticalMinimumFt(ownship.AltitudeFtMSL, found.FeetAt)
	var level int
	if climbing {
		level = int(math.Ceil((found.FeetAt+minimum)/1000)) * 1000
	} else {
		level = int(math.Floor((found.FeetAt-minimum)/1000)) * 1000
	}
	for tries := 0; tries < 4 && level > 0; tries++ {
		if m.mayResolveTo(ctx, input, level, climbing) {
			if _, lost := m.conflict(ctx, input, level); !lost {
				// Said as a climb or a descent from where the aircraft is, not
				// from the traffic: an aircraft climbing in trail is stopped
				// below its leader with a climb, not told to descend.
				return level, float64(level) > ownship.AltitudeFtMSL
			}
		}
		if climbing {
			level += 1000
		} else {
			level -= 1000
		}
	}
	return 0, climbing
}

// safetyAlert is FAA JO 7110.65 2-1-6: an aircraft coming into unsafe
// proximity to another is told so at once, with a level that resolves it where
// there is one. One alert per encounter. A loss of separation that is not that
// is planned around (plannedStop).
func (m *Module) safetyAlert(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	ownship := input.World.Ownship
	if !ownship.InFlight() {
		return contract.Outcome{}, false, nil
	}
	target := ownship.HeadedFor(assignedLevel(state))
	others := m.others(ctx, input)
	if input.Since().Sub(state.AlertedAt) >= alertHold {
		alertsEnded(rec, state, m.foresee(ctx, state, input, contract.EncounterOverAt(target, state.WantedFt)), others)
	}
	planned := m.foresee(ctx, state, input, target)
	for _, other := range others {
		urgentAlready := slices.Contains(state.UrgentTracks, other.Track.ID)
		if urgentAlready {
			continue
		}
		where := see(ownship, other.Track.LatitudeDeg, other.Track.LongitudeDeg)
		found, unsafe := m.unsafe(ctx, state, input, target, other)
		if !unsafe {
			found, lost := planned.loses(other, alertHorizon)
			if !lost || m.theirsToWork(ctx, input, other) {
				continue
			}
			if alerted(state, other.Track.ID) {
				// Already worked: stopped short of it, or told about it. Inside
				// a minute, and only once, it is climbed over.
				if outcome, said, err := m.climbOver(ctx, rec, state, input, other, found, where); said || err != nil {
					return outcome, true, err
				}
				continue
			}
			if outcome, said, err := m.plannedStop(ctx, rec, state, input, other, found, where, target); said || err != nil {
				return outcome, true, err
			}
			continue
		}
		rec.Add(eventSafetyAlert, safetyAlert{
			At: input.Since(), TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()), DistanceNM: found.Miles,
			Kind: alertUrgent,
		})
		level, climbing := m.resolution(ctx, input, found)
		if state.Approach != nil && state.Emergency != nil {
			// An aircraft in distress keeps its approach; the other one moves
			// (2-1-4).
			level = 0
		}
		if assigned, known := assignedLevel(state); known && level < assigned && state.sinceTerrainAlert(input.Since()) {
			// Climbing for the ground, and not stopped short of it.
			level = 0
		}
		cancelling := state.Approach != nil && level > 0
		text := m.safetyAlertWords(ctx, input, where, other.Track, level, climbing, cancelling)
		if level == 0 {
			outcome, err := rec.speak(input, contract.CategorySafetyAlert, text)
			return outcome, true, err
		}
		if cancelling {
			// Nobody climbs and flies an approach down at once. The approach
			// is over, and the vectors to another give the levels back
			// (breakingOff, startVectors).
			rec.Add(eventMissedApproach, missedApproach{Runway: state.Approach.Runway, Cancelled: true})
			outcome, err := m.issueAlertLevel(ctx, rec, input, contract.CategorySafetyAlert, level, climbing, text, cancelOutstanding(state)...)
			if err == nil && outcome.Transmission != nil {
				// Before the level: the aircraft leaves the approach to take it.
				outcome.Transmission.Elements = append(
					[]contract.Element{contract.Actionless(contract.ElementCancelApproach)}, outcome.Transmission.Elements...)
			}
			return outcome, true, err
		}
		// The level the aircraft was going to is owed to it once the traffic
		// is clear. A resolution is for one encounter; without this it became
		// the aircraft's level for good, and nobody gave the old one back.
		oweReplacedLevel(rec, state, previousLevel(state), level)
		// What is read back, reminded and corrected is the instruction, not the
		// alert, whose traffic position is out of date a few seconds later.
		outcome, err := m.issueAlertLevel(ctx, rec, input, contract.CategorySafetyAlert, level, climbing, text)
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// breakOffWindow is how long an aircraft whose approach was cancelled has to
// reach the level it was given before it is worked again regardless: an alert
// the cockpit never heard must not leave it with nobody working it.
const breakOffWindow = 90 * time.Second

// breakingOff is an aircraft still on its way to the level its approach
// was cancelled for. Nothing is given it until it is there: cleared again on
// the next report, it would be turned back down into the same traffic.
func breakingOff(state State, input contract.Input) bool {
	assigned, known := assignedLevel(state)
	return state.BrokenOff && known && input.Since().Sub(state.Assigned.At) < breakOffWindow &&
		math.Abs(input.World.Ownship.AltitudeFtMSL-float64(assigned)) > maintainWithinFt
}

// A predicted loss of separation is planned around, not alerted.
//
// 2-1-6's safety alert is for an aircraft the controller sees in unsafe
// proximity, and it is the one transmission that comes before everything
// else. Every encounter predicted inside two minutes was said that way —
// "traffic alert … advise you descend and maintain one five thousand
// immediately" for a B712 four miles away and 3,100 feet below a descent
// (A62) — and after that every one inside a minute, which on one final at
// Washington was thirty in twenty-five minutes (A86). A controller does what
// they do with any level that is not separated: they stop the descent short
// of the traffic, say why, and give the rest when it is clear (5-5-4), or
// climb the aircraft over it, or call it. "Traffic alert" and "immediately" are
// kept for contract.Proximity. Inside imminentHorizon a loss nothing
// short of the traffic avoids is climbed over.
const imminentHorizon = time.Minute

const (
	// alertUrgent is 2-1-6's safety alert, alertStopped a level stopped short
	// of traffic, alertAdvised traffic called with nothing to give.
	alertUrgent  = "urgent"
	alertStopped = "stopped"
	alertAdvised = "advised"
	// alertClimbed is a climb over it, said as an ordinary instruction.
	alertClimbed = "climbed"
)

// climbOver takes an aircraft up out of a loss less than a minute away, as an
// ordinary instruction with the traffic it is for. Never one cleared for its
// approach, whose levels are the approach's, and never twice in a minute: the
// first climb is given the time to work.
func (m *Module) climbOver(ctx context.Context, rec *recorder, state State, input contract.Input, other otherAircraft,
	found encounter, where relative) (contract.Outcome, bool, error) {

	if found.After > imminentHorizon || state.Approach != nil || (alerted(state, other.Track.ID) &&
		input.Since().Sub(state.AlertedAt) < alertHold) {
		return contract.Outcome{}, false, nil
	}
	level, climbing := m.resolution(ctx, input, found)
	if level == 0 || !climbing {
		return contract.Outcome{}, false, nil
	}
	if assigned, known := assignedLevel(state); known && assigned >= level {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventSafetyAlert, safetyAlert{
		At: input.Since(), TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()), DistanceNM: found.Miles,
		Kind: alertClimbed,
	})
	oweReplacedLevel(rec, state, previousLevel(state), level)
	parts := append(trafficParts(where, other.Track), assignWords(verbClimb, level, m.airportFor(ctx, input)))
	outcome, err := m.issueAlertLevel(ctx, rec, input, contract.CategoryInstruction, level, true,
		address(input.Flight.Callsign, then(joined(", ", parts...), ".")))
	return outcome, true, err
}

// plannedStop stops a climb or descent short of traffic predicted a minute or
// two away, as an ordinary instruction with the traffic it is for, and calls
// the traffic alone where no level short of it is separated. It never turns
// the aircraft back through the level it is at: that is a resolution, and only
// an alert gives one.
func (m *Module) plannedStop(ctx context.Context, rec *recorder, state State, input contract.Input, other otherAircraft,
	found encounter, where relative, target float64) (contract.Outcome, bool, error) {

	ownship := input.World.Ownship
	traffic := trafficParts(where, other.Track)
	level := 0
	if math.Abs(target-ownship.AltitudeFtMSL) >= partWayMarginFt {
		if stop, exact := m.clearLevel(ctx, input, int(target)); !exact && stop > 0 {
			level = stop
		}
	}
	if soon, _ := m.wayAhead(ctx, state, input); level > 0 && float64(level) > ownship.AltitudeFtMSL && !m.clears(ctx, input, level, m.lowestAhead(ctx, state, input, soon)) {
		// The climb is for the ground ahead, and is not stopped below it (A91).
		level = 0
	}
	event := safetyAlert{
		At: input.Since(), TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()), DistanceNM: found.Miles,
		Kind: alertAdvised,
	}
	if level == 0 {
		if outcome, said, err := m.climbOver(ctx, rec, state, input, other, found, where); said || err != nil {
			return outcome, said, err
		}
		if state.Called(other.Track.ID) {
			// Called already, and nothing to give: the encounter is open and
			// quiet until it is over or inside a minute.
			rec.Add(eventSafetyAlert, event)
			return contract.Outcome{}, false, nil
		}
		rec.Add(eventSafetyAlert, event)
		rec.Add(eventTrafficCalled, trafficCalled{TrackID: other.Track.ID, Clock: where.Clock, DistanceNM: where.DistanceNM})
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			address(input.Flight.Callsign, then(joined(", ", traffic...), ".")))
		return outcome, true, err
	}
	event.Kind = alertStopped
	rec.Add(eventSafetyAlert, event)
	oweReplacedLevel(rec, state, previousLevel(state), level)
	climbing := float64(level) > ownship.AltitudeFtMSL
	verb := verbDescend
	if climbing {
		verb = verbClimb
	}
	parts := append(traffic, assignWords(verb, level, m.airportFor(ctx, input)))
	if !climbing {
		parts = append(parts, line("expect_lower"))
	}
	outcome, err := m.issueAlertLevel(ctx, rec, input, contract.CategoryInstruction, level, climbing,
		address(input.Flight.Callsign, then(joined(", ", parts...), ".")))
	return outcome, true, err
}

// owedLevel gives the level traffic or the ground kept the aircraft from, once
// it is clear, without the pilot asking again; over ground that steps down, a
// step at a time.
func (m *Module) owedLevel(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	wanted := state.WantedFt
	if len(state.AlertedTracks) > 0 {
		// An encounter still open: the rest of the level comes back when it is
		// over, and as much of it as is separated now.
		return m.stepTowardOwed(ctx, rec, state, input)
	}
	if wanted == 0 {
		return contract.Outcome{}, false, nil
	}
	if assigned, known := assignedLevel(state); known && assigned == wanted {
		return contract.Outcome{}, false, nil
	}
	if !m.levelIsMine() || m.steppedAbove(ctx, state, input, wanted) {
		return contract.Outcome{}, false, nil
	}
	going := m.goingTo(ctx, state, input)
	mountains := state.WantedOverGround && m.terrain != nil && m.belowSectors(ctx, input)
	if mountains && going > wanted && going-wanted < leastStepFt {
		return contract.Outcome{}, false, nil
	}
	if ground := m.raisedOver(ctx, input, wanted, m.descentFloor(ctx, state, input)); ground > wanted {
		standing := min(float64(going), input.World.Ownship.AltitudeFtMSL)
		if float64(ground) > standing-partWayMarginFt || mountains && input.World.Ownship.AltitudeFtMSL > float64(going+stepWithinFt) {
			return contract.Outcome{}, false, nil
		}
		wanted = ground
	}
	if _, lost := m.conflict(ctx, input, wanted); lost {
		return contract.Outcome{}, false, nil
	}
	if state.WantedOverGround {
		outcome, err := m.issueOverGround(ctx, rec, state, input, wanted, m.verbTo(ctx, input, wanted))
		return outcome, true, err
	}
	climbing := float64(wanted) > input.World.Ownship.AltitudeFtMSL
	outcome, err := m.issueLevel(ctx, rec, input, wanted, m.levelWords(ctx, input, wanted, climbing))
	return outcome, true, err
}

// Steps down over ground that falls away, at a field in mountains. Into Salzburg from the west five were
// given in a minute, each as the mountain before it was passed, and the last for
// a hundred feet (A96).
const (
	// stepWithinFt is how near its level an aircraft is given the next of them.
	// The whole of what is owed is given as soon as it can be.
	stepWithinFt = 500
	// leastStepFt is the least worth saying: an aircraft less than this above
	// where final is joined is taken as being there (descent, vectorToFinal).
	leastStepFt = 300
)

// worthStepping reports a level with a heading that goes all the way to where
// final is joined, or far enough toward it over the ground to be worth saying. A
// step of two hundred feet into Kelowna was taken back half a minute later.
func (f *final) worthStepping(state State, join, level int) bool {
	assigned, known := assignedLevel(state)
	return !f.measured || !known || level <= join || assigned-level >= partWayMarginFt
}

// stepTowardOwed brings an aircraft down from an alert's level as far as the
// traffic allows while the encounter is still open.
//
// Into Toronto Approach climbed AC21 from three thousand one hundred to six
// thousand for a B738 converging at four thousand, and then held it there in
// silence: the B738 settled 0.4 miles away on nearly the same track at 3,168
// feet, the level owed was its level, and the encounter could not end while
// the two flew on together. Waiting for the owed level was right; saying
// nothing and keeping the aircraft 2,800 feet above the traffic was not. The
// nearest separated level below is given now, with "expect lower" (FAA JO
// 7110.65 5-5-4), once the aircraft has reached the alert's level and has
// nothing waiting to be read back; the rest when the traffic is clear (A19).
func (m *Module) stepTowardOwed(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	wanted := state.WantedFt
	assigned, known := assignedLevel(state)
	if wanted == 0 || !known || wanted >= assigned || awaitingReadback(state) {
		return contract.Outcome{}, false, nil
	}
	if m.steppedAbove(ctx, state, input, wanted) {
		return contract.Outcome{}, false, nil
	}
	if math.Abs(input.World.Ownship.AltitudeFtMSL-float64(assigned)) >= 300 {
		// Still getting to the level the alert gave; reversing it now is the
		// one thing a resolution must not do.
		return contract.Outcome{}, false, nil
	}
	floor := m.descentFloor(ctx, state, input)
	level, exact := m.clearLevelOver(ctx, input, m.raisedOver(ctx, input, wanted, floor), floor)
	if level == 0 || level > assigned-1000 || !m.levelIsMine() {
		return contract.Outcome{}, false, nil
	}
	descend := m.descentWords(ctx, state, input, level)
	words := address(input.Flight.Callsign, then(descend, "."))
	if !exact {
		words = address(input.Flight.Callsign, then(joined(", ", descend, line("expect_lower")), "."))
	}
	outcome, err := m.issueLevel(ctx, rec, input, level, words)
	return outcome, true, err
}

// recordLevels writes every level this outcome assigned into the shared record
// every other position separates from.
func (m *Module) recordLevels(ctx context.Context, input contract.Input, outcome contract.Outcome) {
	for _, feet := range levelsIssued(outcome) {
		contract.RecordLevel(ctx, m.levels, input, contract.RoleApproach, feet, levelLifetime)
	}
}

// levelOwed is a level traffic or the ground kept the aircraft from, still owed
// to it.
type levelOwed struct {
	AltitudeFt int `json:"altitudeFt"`
	// Ground is one only the ground on the way keeps from it (A91).
	Ground bool `json:"ground,omitempty"`
}

// alertEnded is an encounter over: the aircraft may be alerted about that one
// again if it converges again.
type alertEnded struct {
	TrackID string `json:"trackId"`
}

// safetyAlert is a predicted loss of separation this position told the pilot
// about (FAA JO 7110.65 2-1-6).
type safetyAlert struct {
	At         time.Time `json:"at"`
	TrackID    string    `json:"trackId"`
	InSeconds  int       `json:"inSeconds"`
	DistanceNM float64   `json:"distanceNm"`
	// Kind is how it was worked: urgent (2-1-6, and what an event without
	// one was), stopped short, or advised.
	Kind string `json:"kind,omitempty"`
}

// flownAs is the aircraft as it will be flown for the next few minutes, which
// is what a conflict is predicted from.
//
// An aircraft cleared for the approach and intercepting is not going to keep
// its intercept heading: it turns onto the final course and flies down it.
// Into Chengdu AC21, cleared for the ILS 20R and turning on at heading 228,
// was projected across the final toward MU5470, an A321 coming the other way
// three miles east of it, to a closest point of 2.97 miles, and told "traffic
// alert, climb and maintain seven thousand immediately". It joined the
// localizer and passed MU5470 3.4 miles apart (A38). Cleared and within the
// intercept area, it is projected from the point on final abeam it, along the
// final course. Anything else is projected as it is flying.
func (m *Module) flownAs(ctx context.Context, state State, input contract.Input) contract.AircraftState {
	ownship := input.World.Ownship
	cleared := state.Approach
	if cleared == nil || cleared.Ident == "" {
		return ownship
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return ownship
	}
	var procedure contract.Procedure
	for _, published := range field.Approaches(cleared.Runway) {
		if published.Ident == cleared.Ident {
			procedure = published
		}
	}
	if procedure.Ident == "" {
		return ownship
	}
	f, drawn := m.finalFor(ctx, input, cleared.Runway, procedure)
	if !drawn || !f.converging(ownship) {
		return ownship
	}
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if outbound <= 0 || math.Abs(left) > interceptLateralNM {
		return ownship
	}
	meters := outbound * metersPerNauticalMile
	east, north := -f.unitEast*meters, -f.unitNorth*meters
	projected := ownship
	projected.LatitudeDeg = f.thresholdLat + north/metersPerDegreeLatitude
	projected.LongitudeDeg = f.thresholdLon + east/(metersPerDegreeLatitude*math.Cos(f.thresholdLat*math.Pi/180))
	projected.HeadingDeg = f.trueCourse
	return projected
}
