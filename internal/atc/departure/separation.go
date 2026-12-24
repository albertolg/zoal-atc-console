package departure

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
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
	// alertHorizon is how close in time a predicted loss has to be before this
	// position acts on it rather than leave it to the next level.
	alertHorizon = 2 * time.Minute
	sampleEvery  = 10 * time.Second
	// separationConsideredNM is how far away another aircraft can be and still
	// be projected.
	separationConsideredNM = 40.0
	// levelLifetime is how long an assigned level stands in the shared record
	// without being assigned again.
	levelLifetime = 3 * time.Hour
)

// otherAircraft is another aircraft as separation sees it, with the level it
// has been assigned where any position recorded one.
type otherAircraft = contract.OtherAircraft

func (m *Module) others(ctx context.Context, input contract.Input) []otherAircraft {
	return contract.OthersAirborne(ctx, m.levels, input, func(track contract.Track) bool {
		return see(input.World.Ownship, track.LatitudeDeg, track.LongitudeDeg).DistanceNM <= separationConsideredNM
	})
}

type encounter = contract.Encounter

// checkedAhead is how far ahead a level is checked before it is given.
var checkedAhead = contract.LevelHorizon{Levelled: levelledHorizon, Longest: longestHorizon}

// encounters is what this position looks for on a position report: unsafe
// proximity, which is what an alert is for (2-1-6), and otherwise a loss of its
// minima inside the alert horizon.
var encounters = contract.EncounterWatch{Danger: contract.TerminalProximity, Minima: minima, Within: alertHorizon}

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
// bind an altitude it assigns). Nothing part way is under lowestFt, what the
// ground allows (lowestLevel). A level of zero is none at all.
func (m *Module) clearLevel(ctx context.Context, input contract.Input, wantedFt, lowestFt int) (int, bool) {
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
		if m.aboveSea(ctx, input, level) < lowestFt || !m.levelIsMine(ctx, input, level) {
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
func alertsEnded(rec *recorder, state State, ownship contract.AircraftState, target float64, others []otherAircraft) {
	for _, trackID := range state.AlertedTracks {
		over := true
		for _, other := range others {
			if other.Track.ID != trackID {
				continue
			}
			_, lost := lossWith(ownship, target, other, 2*alertHorizon)
			// And clear of it: an encounter that ends while the traffic is
			// still a few miles off ends and starts again on the next report,
			// which is what sent an aircraft out of Miami up, up again and back
			// down inside a minute.
			apart := see(ownship, other.Track.LatitudeDeg, other.Track.LongitudeDeg).DistanceNM >= encounterOverNM
			over = !lost && apart
		}
		if over {
			rec.Add(eventAlertEnded, alertEnded{TrackID: trackID})
		}
	}
}

// encounterOverNM is how far apart an encounter has to be to be over: twice the
// terminal minimum.
const encounterOverNM = 2 * terminalMinimumNM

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
// when it is above or level, above it when it is below. Where the ground is what
// rules out a level below, it is looked for above instead: an aircraft is never
// sent down into the ground to keep it off another.
func (m *Module) resolution(ctx context.Context, state State, input contract.Input, found encounter) (int, bool) {
	climbing := found.FeetAt < input.World.Ownship.AltitudeFtMSL-100
	lowest := m.lowestLevel(ctx, state, input)
	level, ground := m.levelClearOf(ctx, input, found, climbing, lowest)
	if level == 0 && ground && !climbing {
		climbing = true
		level, _ = m.levelClearOf(ctx, input, found, climbing, lowest)
	}
	if level == 0 {
		return 0, climbing
	}
	// Said as a climb or a descent from where the aircraft is, not from the
	// traffic: an aircraft climbing in trail is stopped below its leader with a
	// climb, not told to descend.
	return level, float64(level) > input.World.Ownship.AltitudeFtMSL
}

// levelClearOf is the nearest separated level above or below the traffic, and
// whether the ground ruled one out.
func (m *Module) levelClearOf(ctx context.Context, input contract.Input, found encounter, climbing bool, lowestFt int) (int, bool) {
	ownship, ground := input.World.Ownship, false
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
				if m.aboveSea(ctx, input, level) >= lowestFt {
					return level, ground
				}
				// Clear of the traffic, and the ground is what refuses it.
				ground = true
			}
		}
		if climbing {
			level += 1000
		} else {
			level -= 1000
		}
	}
	return 0, ground
}

// safetyAlert keeps an aircraft from losing separation inside two minutes, with
// a turn or a level that resolves it where there is one. It is FAA JO 7110.65
// 2-1-6's "traffic alert … immediately" only for unsafe proximity; any other
// loss is kept from happening with an ordinary instruction to one of the pair,
// or the traffic is called (#1423). One of each per encounter.
func (m *Module) safetyAlert(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	ownship := input.World.Ownship
	if !ownship.InFlight() {
		return contract.Outcome{}, false, nil
	}
	target := ownship.HeadedFor(assignedLevel(state))
	others := m.others(ctx, input)
	alertsEnded(rec, state, ownship, contract.EncounterOverAt(target, state.WantedFt), others)
	told := contract.EncountersTold{Urgent: state.UrgentTracks, All: state.AlertedTracks}
	for found, urgent := range encounters.Due(input, target, others, told) {
		other := found.Other
		where := see(ownship, other.Track.LatitudeDeg, other.Track.LongitudeDeg)
		event := safetyAlert{TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()),
			DistanceNM: found.Miles, Planned: !urgent}
		category := contract.CategorySafetyAlert
		if !urgent {
			category = contract.CategoryInstruction
		}
		// A turn first. FAA JO 7110.65 2-1-6 offers "advise you turn left
		// heading ... immediately" alongside a climb or descent, and 5-6-1
		// vectors for separation: a departure turned away keeps its climb, and
		// the spacing opens however the other aircraft's altitude changes.
		// Out of Miami two climbing departures were resolved by altitude
		// against a guess at where each would level, and the aircraft was told
		// four thousand, five thousand, then four thousand again in a minute.
		if turn, turned := m.resolutionTurn(ctx, state, input, target, other); turned {
			rec.Add(eventSafetyAlert, event)
			rec.Add(eventVectorIssued, vectorIssued{Vector: turn})
			words := m.safetyAlertTurnWords(ctx, input, where, other.Track, turn)
			if !urgent {
				words = together(input.Flight.Callsign, trafficWords(input.Flight.Callsign, where, other.Track), turn.Words())
			}
			outcome, err := rec.instruct(input, category, words, turn.elements(),
				readbacks.Arm(turn.ID, input.Since()))
			return outcome, true, err
		}
		// A level only against a level that is known; otherwise the alert
		// alone, which tells the pilot where the traffic is.
		level, climbing := 0, false
		if other.LevelKnown {
			level, climbing = m.resolution(ctx, state, input, found)
		}
		if level == 0 && !urgent {
			// Nothing to keep them apart with yet: the traffic is called, once,
			// and every report looks for a turn or a level again.
			if state.Called(other.Track.ID) {
				continue
			}
			rec.Add(eventTrafficCalled, trafficCalled{TrackID: other.Track.ID, Clock: where.Clock,
				DistanceNM: where.DistanceNM, At: input.Since()})
			outcome, err := rec.speak(input, contract.CategoryAdvisory, trafficWords(input.Flight.Callsign, where, other.Track))
			return outcome, true, err
		}
		rec.Add(eventSafetyAlert, event)
		text := m.safetyAlertWords(ctx, input, where, other.Track, level, climbing)
		if level == 0 {
			outcome, err := rec.speak(input, category, text)
			return outcome, true, err
		}
		if !urgent {
			text = together(input.Flight.Callsign, trafficWords(input.Flight.Callsign, where, other.Track),
				m.levelWords(ctx, input, level, climbing))
		}
		// The level the aircraft was going to is owed to it once the traffic
		// is clear. A resolution is for one encounter; without this it became
		// the aircraft's level for good, and nobody gave the old one back.
		oweReplacedLevel(rec, state, assignedAltitude(state), level)
		// What is read back, reminded and corrected is the instruction, not the
		// alert, whose traffic position is out of date a few seconds later.
		outcome, err := m.issueAlertLevel(ctx, rec, input, category, level, climbing, text)
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// owedLevel gives the level traffic kept the aircraft from, once the traffic
// is clear, without the pilot asking again.
func (m *Module) owedLevel(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	wanted := state.WantedFt
	if len(state.AlertedTracks) > 0 {
		// An encounter still open: the level comes back when it is over.
		return contract.Outcome{}, false, nil
	}
	if wanted == 0 {
		return contract.Outcome{}, false, nil
	}
	if assigned, known := assignedLevel(state); known && assigned == wanted {
		return contract.Outcome{}, false, nil
	}
	if !m.levelIsMine(ctx, input, wanted) {
		return contract.Outcome{}, false, nil
	}
	turn, vectored := m.onVectors(ctx, state, input)
	if vectored && !m.turnClears(ctx, input, turn, wanted) {
		holdVector(rec, &state, turn)
		vectored = false
	}
	along := input
	if vectored {
		along = m.alongTurn(ctx, input, turn)
	} else if m.aboveSea(ctx, input, wanted) < m.lowestLevel(ctx, state, input) {
		// Under the ground ahead: it waits for that as it does for traffic.
		return contract.Outcome{}, false, nil
	}
	if _, lost := m.conflict(ctx, along, wanted); lost {
		return contract.Outcome{}, false, nil
	}
	climbing := float64(wanted) > input.World.Ownship.AltitudeFtMSL
	words := m.levelWords(ctx, input, wanted, climbing)
	// The turn a vector SID owes goes with it, if the check-in could not give
	// it: the climb and the vector were one transmission there, and the vector
	// should not be lost because the traffic delayed the climb.
	if vectored {
		words = together(input.Flight.Callsign, words, turn.Words())
		turn = turn.within(input.TransmissionID(), words)
		rec.Add(eventVectorIssued, vectorIssued{Vector: turn})
	}
	var turned []contract.Element
	if vectored {
		turned = turn.elements()
	}
	outcome, err := m.issueLevel(ctx, rec, input, wanted, words, turned...)
	return outcome, true, err
}

// recordLevels writes every level this outcome assigned into the shared record
// every other position separates from.
func (m *Module) recordLevels(ctx context.Context, input contract.Input, outcome contract.Outcome) {
	for _, feet := range levelsIssued(outcome) {
		contract.RecordLevel(ctx, m.levels, input, contract.RoleDeparture, feet, levelLifetime)
	}
}

// levelOwed is a level traffic kept the aircraft from, still owed to it.
type levelOwed struct {
	AltitudeFt int `json:"altitudeFt"`
}

// alertEnded is an encounter over: the aircraft may be alerted about that one
// again if it converges again.
type alertEnded struct {
	TrackID string `json:"trackId"`
}

// safetyAlert is a predicted loss of separation this position told the pilot
// about (FAA JO 7110.65 2-1-6).
type safetyAlert struct {
	TrackID    string  `json:"trackId"`
	InSeconds  int     `json:"inSeconds"`
	DistanceNM float64 `json:"distanceNm"`
	// Planned is a loss kept from happening with an ordinary instruction,
	// rather than a safety alert.
	Planned bool `json:"planned,omitempty"`
}

// resolutionTurn is a heading away from the traffic that resolves the predicted
// loss: thirty degrees, or forty-five, away from the side the traffic is on,
// and right for traffic head-on (14 CFR 91.113's right-of-way turn). None for
// traffic behind, which no turn moves away from, or where the field's magnetic
// variation is not known.
func (m *Module) resolutionTurn(ctx context.Context, state State, input contract.Input, target float64, other otherAircraft) (Vector, bool) {
	field, issue := m.field(ctx, input)
	if issue != "" || !field.MagneticVariationKnown {
		return Vector{}, false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	relativeDeg := math.Mod(ownshipPosition.BearingTo(other.Track.Position())-ownship.HeadingDeg+360, 360)
	var turn float64
	switch {
	case relativeDeg < 15 || relativeDeg > 345:
		turn = 1
	case relativeDeg < 120:
		turn = -1
	case relativeDeg > 240:
		turn = 1
	default:
		return Vector{}, false
	}
	// The turn that opens the closest approach most, of thirty and forty-five
	// degrees: it need not restore three miles — two aircraft four miles apart
	// head-on are half a minute from each other and no turn does that — but it
	// has to make the encounter clearly less close than flying straight on.
	straight := closestApproachNM(ownship, target, other, alertHorizon)
	best, bestNM, chosen := 0.0, straight+cpaGainNM, false
	for _, by := range []float64{30, 45} {
		turned := ownship
		turned.HeadingDeg = math.Mod(ownship.HeadingDeg+turn*by+360, 360)
		assigned := Vector{HeadingDeg: assignableHeading(contract.SpokenHeadingDegrees(turned.HeadingDeg - field.MagneticVariationDeg))}
		if !m.turnClears(ctx, input, assigned, assignedAltitude(state)) {
			continue
		}
		if _, lost := lossWith(turned, target, other, alertHorizon); !lost {
			best, chosen = turned.HeadingDeg, true
			break
		}
		if nm := closestApproachNM(turned, target, other, alertHorizon); nm >= bestNM {
			best, bestNM, chosen = turned.HeadingDeg, nm, true
		}
	}
	if chosen {
		heading := assignableHeading(contract.SpokenHeadingDegrees(best - field.MagneticVariationDeg))
		vector := Vector{
			ID: input.TransmissionID(), HeadingDeg: heading, Issued: input.Since(),
			Spacing: other.Track.ID, Alert: true,
		}
		if state.Vector != nil && state.Vector.Toward != "" {
			vector.Toward, vector.Procedure = state.Vector.Toward, state.Vector.Procedure
		} else if toward, onRoute, known := m.onCourse(ctx, input); known && onRoute {
			vector.Toward = toward.Ident
		}
		vector.Phrase = contract.PhraseOf(turnWords(input.Flight.Callsign, heading, turn > 0))
		return vector, true
	}
	return Vector{}, false
}

// cpaGainNM is how much further apart a turn has to keep two aircraft at their
// closest to be worth giving.
const cpaGainNM = 0.5

// closestApproachNM is the least lateral distance between the two over the
// horizon at any moment they are inside the vertical minimum, each flying
// straight at its present speed and track; a large number where they never
// are.
func closestApproachNM(ownship contract.AircraftState, targetFt float64, other otherAircraft, horizon time.Duration) float64 {
	closest := math.Inf(1)
	for elapsed := time.Duration(0); elapsed <= horizon; elapsed += sampleEvery {
		ownFt := contract.LevelAfter(ownship.AltitudeFtMSL, targetFt, elapsed)
		otherFt := contract.LevelAfter(other.Track.AltitudeFtMSL, other.TargetFt, elapsed)
		if math.Abs(ownFt-otherFt) >= contract.VerticalMinimumFt(ownFt, otherFt) {
			continue
		}
		own, there := ownship.Ahead(elapsed), other.Track.Straight()(elapsed)
		closest = math.Min(closest, own.SurfaceMeters(there)/metersPerNauticalMile)
	}
	return closest
}

// turnWords is a heading given with the direction of the turn: "turn left
// heading zero two zero".
func turnWords(callsign string, headingDeg int, right bool) contract.Words {
	return address(callsign, then(line("turn_heading",
		"direction", spokenDirection(right), "heading", spokenHeading(headingDeg)), "."))
}

// advisoryHorizon is how far ahead traffic is looked for that may come inside
// the minima: a minute more than the safety alert, so the advisory comes first.
const advisoryHorizon = 3 * time.Minute

// trafficWorthCalling is the nearest aircraft whose proximity may diminish to
// less than the terminal minima (FAA JO 7110.65 2-1-21): predicted inside three
// miles and a thousand feet within advisoryHorizon. Out of Miami six calls went
// out in under three minutes about two aircraft, among them a B738 a thousand
// feet away and passing behind; traffic that stays separated is not news, and
// an aircraft already alerted on has been told about.
func (m *Module) trafficWorthCalling(ctx context.Context, state State, input contract.Input) (contract.Track, relative, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Track{}, relative{}, false
	}
	target := ownship.AltitudeFtMSL
	if assigned, known := assignedLevel(state); known {
		target = float64(assigned)
	}
	var closest contract.Track
	var where relative
	found := false
	for _, other := range m.others(ctx, input) {
		if state.Called(other.Track.ID) || alerted(state, other.Track.ID) {
			continue
		}
		if _, lost := lossWith(ownship, target, other, advisoryHorizon); !lost {
			continue
		}
		seen := see(ownship, other.Track.LatitudeDeg, other.Track.LongitudeDeg)
		if !found || seen.DistanceNM < where.DistanceNM {
			closest, where, found = other.Track, seen, true
		}
	}
	return closest, where, found
}

// A level is checked along the heading the aircraft will fly, and a turn is
// checked against the level it is climbing to.
//
// The check-in answers "radar contact, climb and maintain one two thousand,
// fly heading two five zero, vectors to TUKIR" in one breath, and the climb was
// checked along the heading the aircraft had before it, not the one it was
// given (Approach learned the same in A46). Every other turn — the one a
// pilot asks for, the one a radar-vectored SID owes, the direct once clear of
// the field — was checked against nobody at all.

// flownHeading is the true heading a vector will have the aircraft on: its
// heading where it gives one, the course to its fix where it is a direct.
func (m *Module) flownHeading(ctx context.Context, input contract.Input, vector Vector) (float64, bool) {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return 0, false
	}
	if vector.HeadingDeg > 0 {
		if !field.MagneticVariationKnown {
			return 0, false
		}
		return math.Mod(float64(vector.HeadingDeg)+field.MagneticVariationDeg+360, 360), true
	}
	if vector.Direct && vector.Toward != "" {
		if fix, found := m.fix(ctx, input, vector.Toward); found {
			ownshipPosition := input.World.Ownship.Position()
			return ownshipPosition.BearingTo(geo.At(fix.LatitudeDeg, fix.LongitudeDeg)), true
		}
	}
	return 0, false
}

// alongTurn is the input a level given with this vector is checked on.
func (m *Module) alongTurn(ctx context.Context, input contract.Input, vector Vector) contract.Input {
	if heading, known := m.flownHeading(ctx, input, vector); known {
		return input.OnHeading(heading)
	}
	return input
}

// turnHolds reports whether flying a vector keeps the aircraft separated at
// the level it is going to. A turn that loses separation the present heading
// keeps is not given; one where the present heading is no better is not what
// loses it, and the safety alert is what answers that.
func (m *Module) turnHolds(ctx context.Context, state State, input contract.Input, vector Vector) bool {
	heading, known := m.flownHeading(ctx, input, vector)
	if !known {
		return true
	}
	target := assignedAltitude(state)
	if target <= 0 {
		target = int(input.World.Ownship.AltitudeFtMSL)
	}
	if _, lost := m.conflict(ctx, input.OnHeading(heading), target); !lost {
		return true
	}
	_, already := m.conflict(ctx, input, target)
	return already
}
