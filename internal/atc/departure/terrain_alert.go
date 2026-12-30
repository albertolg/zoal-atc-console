package departure

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An aircraft on this frequency about to come too close to the ground.
//
// terrain.go checks the ground when a heading or a level is given. This checks
// it on every position report, because an aircraft does not always fly what it
// was given. The alert is a first priority (FAA JO 7110.65 2-1-2, 2-1-6): it is
// looked for before anything else, traffic included, and said alone. It is said
// once, until the aircraft is clear of the ground again. contract.TerrainWatch
// decides what counts as too close.
//
// Who is navigating decides what is said (ICAO Doc 4444 15.7.4.2). On a heading
// or a direct of this position's, the aircraft is told to climb at once to a
// safe level: an instruction, read back, and its assigned level from then on.
// Any other is told of the warning and to check its altitude, because its own
// procedure may already turn it away.
//
// An aircraft in an emergency is warned like any other. One already handed on
// is warned until it has left the frequency, and not climbed, because its level
// is the next controller's to give.

// TerrainAlert is the alert this aircraft was given and has not yet flown clear
// of.
type TerrainAlert struct {
	// ID is the transmission, and At when it was decided.
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Climb is an alert that told the aircraft to climb, which Climb on the
	// state holds and a readback answers.
	Climb bool `json:"climb,omitempty"`
	// Attempts is how often it has been sent. One that never played in the
	// cockpit is Unheard, and is said once more.
	Attempts int  `json:"attempts"`
	Unheard  bool `json:"unheard,omitempty"`
	// Answered is the pilot having spoken after it.
	Answered bool `json:"answered,omitempty"`
}

type terrainAlerted struct {
	Alert TerrainAlert `json:"alert"`
	// What was predicted, so an operator can see why it was said.
	InSeconds int `json:"inSeconds"`
	AboveFt   int `json:"aboveFt"`
	GroundFt  int `json:"groundFt"`
}

const (
	// maxTerrainAlertAttempts is how often one alert is sent where the cockpit
	// reports it never played, one on each report. After that it is given again
	// every alertedAgainAfter.
	maxTerrainAlertAttempts = 2
	// alertedAgainAfter is how long after the last try one that has still not played is
	// given again while the ground is ahead. It is said in turn: a cockpit that cannot
	// speak would otherwise put it ahead of everybody each time. One still waiting for the
	// channel when the next is due is not said.
	alertedAgainAfter = 30 * time.Second
	// terrainAnswerWithin is how soon after the alert the pilot's next words
	// are taken as the answer to it.
	terrainAnswerWithin = time.Minute
	// turnFlownWithin is how long after it was given a turn that was read back
	// is taken to be about to happen. It is long enough to turn right round.
	turnFlownWithin = time.Minute
	// landingWithinNM is how near the field it is diverting to an aircraft is
	// taken to be landing. Further out it should not be near the ground.
	landingWithinNM = 15.0
)

// givenAgain is an alert that did not play in any of its tries, and is due once more.
func (a *TerrainAlert) givenAgain(at time.Time) bool {
	return a != nil && a.Unheard && a.Attempts >= maxTerrainAlertAttempts && at.Sub(a.At) >= alertedAgainAfter
}

// terrainAlert says the alert where one is due, and ends the last one where the
// aircraft has flown clear of it.
func (m *Module) terrainAlert(ctx context.Context, rec *recorder, state *State, input contract.Input) (contract.Outcome, bool, error) {
	if m.terrain == nil || !watchedHere(*state, input) {
		return contract.Outcome{}, false, nil
	}
	terrainWatch := m.terrainWatch(ctx, *state, input)
	found := terrainWatch.Look(ctx, m.terrain)
	standing := state.TerrainAlert
	again := standing.givenAgain(input.Since())
	if found.Verdict == contract.TerrainClear && standing != nil {
		state.TerrainAlert = nil
		rec.Add(eventTerrainCleared, struct{}{})
		return contract.Outcome{}, false, nil
	}
	if found.Verdict != contract.TerrainUnsafe ||
		(standing != nil && !again && !(standing.Unheard && standing.Attempts < maxTerrainAlertAttempts)) {
		return contract.Outcome{}, false, nil
	}
	climb, told := m.terrainClimb(ctx, *state, input)
	alert := TerrainAlert{ID: input.TransmissionID(), At: input.Since(), Attempts: 1, Climb: told}
	if standing != nil {
		alert.Attempts = min(standing.Attempts+1, maxTerrainAlertAttempts)
	}
	rec.Add(eventTerrainAlert, terrainAlerted{
		Alert: alert, InSeconds: int(found.After.Seconds()),
		AboveFt: int(math.Round(found.AboveFt)), GroundFt: int(math.Round(found.GroundFt)),
	})
	if told {
		category := contract.CategorySafetyAlert
		if again {
			category = contract.CategoryInstruction
		}
		outcome, err := m.issueTerrainClimb(ctx, rec, *state, input, climb, category)
		return standsUntilNext(again, input, outcome), true, err
	}
	category := contract.CategorySafetyAlert
	if again {
		category = contract.CategoryAdvisory
	}
	outcome, err := rec.speak(input, category, m.terrainCheckWords(ctx, input))
	return standsUntilNext(again, input, outcome), true, err
}

// standsUntilNext lets an alert given again wait for the channel until the next is due.
func standsUntilNext(again bool, input contract.Input, outcome contract.Outcome) contract.Outcome {
	if again && outcome.Transmission != nil {
		outcome.Transmission.StaleAt = input.Since().Add(alertedAgainAfter)
	}
	return outcome
}

// watchedHere reports whether the aircraft is this position's to warn. One
// handed on still is while it has not left, unless the position it went to is
// on this same channel and warns it there.
func watchedHere(state State, input contract.Input) bool {
	return state.HandedTo == "" ||
		(!state.LeftFrequency && state.HandedFrequencyHz != input.Station.FrequencyHz)
}

// terrainWatch is this aircraft as the contract looks at it: a departure near
// the runway it left, stopping a descent at the level it was assigned, and one
// diverting as landing where it is going.
func (m *Module) terrainWatch(ctx context.Context, state State, input contract.Input) contract.TerrainWatch {
	ownship := input.World.Ownship
	watch := contract.TerrainWatch{Aircraft: ownship}
	if diverting(state) {
		watch.Runway = m.terrainRunway(ctx, state.Emergency.Airport, "", ownship.Position())
		watch.Landing = watch.Runway != nil && watch.Runway.Threshold.DistanceNM(ownship.Position()) <= landingWithinNM
		return watch
	}
	watch.Runway = m.terrainRunway(ctx, input.Station.Facility, state.DepartureRunway, ownship.Position())
	watch.LevelFt = float64(m.aboveSea(ctx, input, assignedAltitude(state)))
	if vector, on := m.steering(ctx, state, input); on && vector.ReadBack && input.Since().Sub(vector.Issued) < turnFlownWithin {
		if along, known := m.wayAlong(ctx, input, vector); known {
			watch.Path = along.path
		}
	}
	return watch
}

// terrainRunway is the runway an aircraft may be near the ground at: the one it
// departed, or the one with the end nearest it. A field with no diagram is its
// published position, which still covers the mile around it.
func (m *Module) terrainRunway(ctx context.Context, icao, departed string, at geo.Point) *contract.TerrainRunway {
	if m.airports == nil {
		return nil
	}
	field, found, err := m.airports.Airport(ctx, icao)
	if err != nil || !found {
		return nil
	}
	fieldPosition := field.Position()
	if !fieldPosition.Usable() {
		return nil
	}
	runway := &contract.TerrainRunway{Threshold: fieldPosition, End: fieldPosition, ElevationFt: field.ElevationFt}
	if m.surfaces == nil {
		return runway
	}
	surface, found, err := m.surfaces.Surface(ctx, icao)
	if err != nil || !found {
		return runway
	}
	runways := surface.Runways
	if left, known := surface.FindRunway(departed); known {
		runways = []contract.Runway{left}
	}
	nearestNM := math.Inf(1)
	for _, pavement := range runways {
		if len(pavement.Ends) != 2 {
			continue
		}
		for i, end := range pavement.Ends {
			endPosition := end.Position()
			if miles := endPosition.DistanceNM(at); miles < nearestNM {
				nearestNM = miles
				runway.Threshold, runway.End = end.Position(), pavement.Ends[1-i].Position()
			}
		}
	}
	return runway
}

// terrainClimb is the climb an alert gives: the minimum on the way the aircraft
// is going, the level that reaches it, and a turn where one helps.
type terrainClimb struct {
	minimumFt, levelFt int
	turn               *Vector
}

// terrainClimb is the climb for an aircraft this position is navigating, where
// the ground ahead has a known minimum. It is the lowest whole thousand that
// reaches it, or the level the aircraft is assigned where that is higher.
// Traffic and the top of this airspace do not hold it down: both can be worked
// once the aircraft is clear of the ground.
func (m *Module) terrainClimb(ctx context.Context, state State, input contract.Input) (terrainClimb, bool) {
	vector, on := m.steering(ctx, state, input)
	if !on || state.HandedTo != "" {
		return terrainClimb{}, false
	}
	needed := m.lowestAlong(ctx, input, vector)
	if needed <= 0 {
		return terrainClimb{}, false
	}
	level := int(math.Ceil(float64(needed)/levelStepFt)) * levelStepFt
	for m.aboveSea(ctx, input, level) < needed && level < altitudeCeilingFt {
		level += levelStepFt
	}
	level = max(level, assignedAltitude(state))
	if float64(m.aboveSea(ctx, input, level)) <= input.World.Ownship.AltitudeFtMSL {
		return terrainClimb{}, false
	}
	climb := terrainClimb{minimumFt: needed, levelFt: level}
	if turn, found := m.turnFromGround(ctx, state, input, vector, level); found {
		climb.turn = &turn
	}
	return climb, true
}

// turnFromGround is the turn toward the aircraft's route this position has for
// it, where the climb clears the ground on that and not on the heading it is
// flying. No heading is looked for beyond that one.
func (m *Module) turnFromGround(ctx context.Context, state State, input contract.Input, flying Vector, levelFt int) (Vector, bool) {
	if flying.Direct || m.turnClears(ctx, input, flying, levelFt) {
		return Vector{}, false
	}
	turn, found := m.towardTheProcedure(ctx, state, input)
	if !found {
		turn, found = m.turnOnCourse(ctx, input, true)
	}
	state.Climb = &Climb{AltitudeFt: levelFt}
	if !found || !m.turnClears(ctx, input, turn, levelFt) || !m.turnHolds(ctx, state, input, turn) {
		return Vector{}, false
	}
	return turn, true
}

// issueTerrainClimb says the alert and records its climb as the assigned level.
// What is read back is the climb, and the turn where there is one.
func (m *Module) issueTerrainClimb(ctx context.Context, rec *recorder, state State, input contract.Input, climb terrainClimb,
	category contract.TransmissionCategory) (contract.Outcome, error) {
	if state.WantedFt != 0 && state.WantedFt < climb.levelFt {
		// Owed for traffic, and under what the ground needs.
		rec.Add(eventLevelOwed, levelOwed{})
	}
	spoken := m.terrainClimbWords(ctx, input, climb)
	if climb.turn != nil {
		_, elements := m.recordClimbingTurn(ctx, rec, input, *climb.turn, climb.levelFt)
		return rec.instruct(input, category,
			together(input.Flight.Callsign, spoken, climb.turn.Words()), elements,
			readbacks.Arm(input.TransmissionID(), input.Since()))
	}
	if state.sharesVector() && state.Vector.Own != "" {
		// The heading is still to be read back, and the level it went out with
		// is not the aircraft's any more.
		alone := *state.Vector
		alone.Phrase = contract.Phrase{Text: alone.Own, Said: alone.OwnSaid}
		rec.Add(eventVectorIssued, vectorIssued{Vector: alone})
	}
	return m.issueAlertLevel(ctx, rec, input, category, climb.levelFt, true, spoken)
}

// terrainAnswered is the pilot's first words after the alert. Once the pilot
// says action is being taken no further alert is owed (2-1-6), so "checking
// altitude" or "climbing" is accepted in silence rather than asked about. A
// readback of the climb is checked as any readback is, and one of something
// else still owed is taken as that where it is right. taken is false where what
// was said is something else altogether.
func (m *Module) terrainAnswered(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, judged judgement) (outcome contract.Outcome, taken bool, err error) {
	alert := state.TerrainAlert
	if alert == nil || alert.Answered || input.Since().Sub(alert.At) > terrainAnswerWithin {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventTerrainAnswered, struct{}{})
	switch judged.Intent {
	case intentReadback, intentCheckIn:
		// "Passing four thousand for six thousand" reads as a check-in, and
		// this aircraft has made its own.
		if alert.Climb {
			outcome, err = m.readback(ctx, rec, state, stateVersion, input, judged)
			return outcome, true, err
		}
	case intentOffProcedure, intentUnknown:
		outcome, err = rec.Silent("departure_terrain_alert_answered")
		return outcome, true, err
	default:
		return contract.Outcome{}, false, nil
	}
	if owed, waiting := outstanding(state); waiting {
		verdict, err := readback.Check(ctx, readback.Request{
			Model: m.model, Role: contract.RoleDeparture,
			Instruction:  readback.Instruction{Text: owed.text.Text},
			Input:        input,
			StateVersion: stateVersion,
		})
		if err != nil {
			return contract.Outcome{}, true, err
		}
		if verdict.Result == readback.Correct {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: owed.id, ReadBack: true})
			outcome, err = rec.Silent("departure_readback_correct", readbacks.Cancel(owed.id))
			return outcome, true, err
		}
	}
	outcome, err = rec.Silent("departure_terrain_alert_answered")
	return outcome, true, err
}

// terrainClimbWords is the alert to an aircraft this position is navigating, in
// the words of the field's state.
func (m *Module) terrainClimbWords(ctx context.Context, input contract.Input, climb terrainClimb) contract.Words {
	field, _ := m.field(ctx, input)
	flightLevel := field.FlightLevel(float64(climb.levelFt))
	assign := assignWords(verbClimb, climb.levelFt, field)
	var parts []contract.Words
	switch field.Standard() {
	case contract.StandardCanada:
		// NAV CANADA's IFR Phraseology. The safe altitude is the climb.
		parts = []contract.Words{line("terrain_warning", "level", spokenAltitude(climb.levelFt, flightLevel))}
	case contract.StandardICAO, contract.StandardUK:
		// Doc 4444 12.6.1.2 and CAP 413 5.10.
		parts = []contract.Words{line("terrain_alert"), assign}
		if setting := m.alertAltimeter(ctx, input, "qnh"); setting != nil && !flightLevel {
			parts = append(parts, setting)
		}
	default:
		// FAA JO 7110.65 2-1-6. It has no climb in it, which goes before the
		// minimum because it is the part to act on.
		parts = []contract.Words{line("low_altitude_alert"), assign,
			line("minimum_vectoring_altitude", "level", spokenAltitude(climb.minimumFt, false))}
	}
	return address(input.Flight.Callsign, then(joined(", ", parts...), "."))
}

// terrainCheckWords is the alert to an aircraft navigating on its own.
func (m *Module) terrainCheckWords(ctx context.Context, input contract.Input) contract.Words {
	ownship := input.World.Ownship
	field, _ := m.field(ctx, input)
	var parts []contract.Words
	setting := func(key string) {
		// At the flight levels it is not flying on the field's setting.
		if said := m.alertAltimeter(ctx, input, key); said != nil && !field.FlightLevel(ownship.AltitudeFtMSL) {
			parts = append(parts, said)
		}
	}
	switch field.Standard() {
	case contract.StandardCanada:
		parts = append(parts, line("low_altitude_alert_verify"))
		setting("qnh")
		ground := m.ground(ctx, input)
		if minimum, known := ground.minimum(ctx, ownship.Straight().For(contract.UnplannedVector)...); known {
			parts = append(parts, line("minimum_ifr_altitude", "level", spokenAltitude(minimum, false)))
		}
	case contract.StandardUK:
		parts = append(parts, line("terrain_alert_check"))
		setting("qnh")
	case contract.StandardICAO:
		// Doc 4444 12.6.1.1.
		parts = append(parts, line("low_altitude_warning"))
		setting("qnh_is")
	default:
		// 2-1-6 has no altimeter in it, and gives a minimum only for an
		// aircraft being vectored.
		parts = append(parts, line("low_altitude_alert"))
	}
	return address(input.Flight.Callsign, then(joined(", ", parts...), "."))
}

// alertAltimeter is the field's own setting in the unit it reported, or nothing
// where there is no fresh report. qnh is how this state says one in
// hectopascals; a report in inches is an altimeter setting, with the field's
// name in Canada.
func (m *Module) alertAltimeter(ctx context.Context, input contract.Input, qnh string) contract.Words {
	if m.weather == nil || input.Station.Facility == "" {
		return nil
	}
	observation, found, err := m.weather.Observed(ctx, input.Station.Facility)
	if err != nil || !found || observation.ObservedAt.IsZero() ||
		input.Since().Sub(observation.ObservedAt) > staleObservation {
		return nil
	}
	if observation.AltimeterUnit == contract.PressureHPa {
		if observation.AltimeterHPa <= 0 {
			return nil
		}
		return line(qnh, "digits", digits(strconv.Itoa(int(math.Round(observation.AltimeterHPa)))))
	}
	if observation.AltimeterInHg <= 0 {
		return nil
	}
	setting := digits(fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100))))
	field, _ := m.field(ctx, input)
	if city := strings.TrimSpace(field.City); city != "" && field.Standard() == contract.StandardCanada {
		return line("place_altimeter", "place", contract.TitleWords(city), "digits", setting)
	}
	return line("altimeter", "digits", setting)
}
