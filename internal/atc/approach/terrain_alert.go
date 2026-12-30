package approach

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// An aircraft on this frequency about to come too close to the ground.
//
// The alert is a first priority (FAA JO 7110.65 2-1-2, 2-1-6), so each
// position report is checked for it before anything else, and it is said
// alone. Traffic due an alert on the same report is called on the next. What
// counts as too close is decided by contract.TerrainWatch. It is said once,
// until the aircraft is clear of the ground again.
//
// What it says depends on who is navigating (ICAO Doc 4444 15.7.4.2). An
// aircraft on this position's heading, or direct to a fix off its route, is
// told to climb at once to the minimum on the way it is going, and that
// becomes its assigned level. It keeps its heading: the climb clears that way,
// and no other is known to be clear. Any other aircraft is warned and told to
// check its altitude. So is one in an emergency, which may be unable to climb.
//
// A climb on the way to final ends the approach, as it does for traffic
// (safetyAlert).

const (
	// maxTerrainAlertAttempts is how often one alert is sent on the next report where
	// the cockpit reports it never played. A cockpit that cannot speak at all would
	// otherwise be sent one on every report, ahead of everybody. After that it is
	// given again every alertedAgainAfter, in turn.
	maxTerrainAlertAttempts = 2
	// terrainAnswerWithin is how soon after the alert the pilot's next words are
	// taken as the answer to it, and how long nothing here sends the aircraft
	// down.
	terrainAnswerWithin = time.Minute
	// nearRunwayNM is how near a field an aircraft nobody here cleared to it
	// is taken to be landing there or taking off.
	nearRunwayNM = 5.0
)

const (
	eventTerrainAlert    = "approach.terrain_alert"
	eventTerrainUnheard  = "approach.terrain_alert_unheard"
	eventTerrainAnswered = "approach.terrain_alert_answered"
	eventTerrainCleared  = "approach.terrain_cleared"
)

// TerrainAlert is the alert this aircraft was given and has not yet flown clear
// of.
type TerrainAlert = contract.TerrainAlert

type terrainAlerted struct {
	contract.TerrainAlerted
	// ClimbFt is the level it was told to climb to, or zero, and Cancelled
	// whether that ended its approach clearance.
	ClimbFt   int  `json:"climbFt,omitempty"`
	Cancelled bool `json:"cancelled,omitempty"`
	// Again is one given after maxTerrainAlertAttempts did not play.
	Again bool `json:"again,omitempty"`
}

// sinceTerrainAlert reports an aircraft still too close to the ground and told
// so within the minute: not one to be given a descent.
func (s *State) sinceTerrainAlert(at time.Time) bool {
	return s.TerrainAlert != nil && at.Sub(s.TerrainAlert.At) <= terrainAnswerWithin
}

// terrainAlert says the alert where one is due. Otherwise it ends the last one
// where the aircraft has flown clear of it.
func (m *Module) terrainAlert(ctx context.Context, rec *recorder, state *State, input contract.Input) (contract.Outcome, bool, error) {
	if m.terrain == nil || input.WorldEvent == nil || input.WorldEvent.Kind != contract.WorldPositionReport || handedOnHere(*state, input) {
		return contract.Outcome{}, false, nil
	}
	found := m.groundAhead(ctx, *state, input)
	state.TerrainAlert = rec.StandingTerrainAlert(eventTerrainCleared, state.TerrainAlert, found)
	attempts, again := maxTerrainAlertAttempts, false
	if last := state.TerrainAlert; last != nil && last.Unheard && last.Attempts >= attempts &&
		input.Since().Sub(last.At) >= alertedAgainAfter {
		attempts, again = last.Attempts+1, true
	}
	due, isDue := state.TerrainAlert.Next(input, found, attempts)
	if !isDue {
		return contract.Outcome{}, false, nil
	}
	due.Alert.Attempts = min(due.Alert.Attempts, maxTerrainAlertAttempts)
	alerted := terrainAlerted{TerrainAlerted: due, Again: again}
	minimumFt := 0
	if m.navigatedHere(ctx, *state, input) {
		minimumFt = m.vectoringMinimum(ctx, *state, input)
	}
	if minimumFt > 0 && state.Emergency == nil {
		alerted.ClimbFt = m.climbTo(ctx, input, minimumFt)
		alerted.Cancelled = state.Approach != nil
	}
	rec.Add(eventTerrainAlert, alerted)
	words := terrainAlertWords(input.Flight.Callsign, m.airportFor(ctx, input), minimumFt, alerted.ClimbFt,
		alerted.Cancelled, m.alertAltimeter(ctx, input, alerted.ClimbFt))
	if alerted.ClimbFt == 0 {
		outcome, err := rec.speak(input, alertCategory(again, false), words)
		return outcome, true, err
	}
	outcome, err := m.climbOffGround(ctx, rec, *state, input, alerted, words)
	return outcome, true, err
}

// handedOnHere reports an aircraft sent on to a position on this same channel.
// It is still heard here, but that position warns it, so it is not warned
// twice.
func handedOnHere(state State, input contract.Input) bool {
	return state.HandedTo != "" && state.HandedFrequencyHz != 0 && state.HandedFrequencyHz == input.Station.FrequencyHz
}

// climbOffGround assigns the climb an alert tells the aircraft to make. The
// instruction alone is what is read back and corrected, as it is for a traffic
// alert, and the descent it stopped is owed.
func (m *Module) climbOffGround(ctx context.Context, rec *recorder, state State, input contract.Input, alerted terrainAlerted,
	words contract.Words) (contract.Outcome, error) {
	assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: alerted.ClimbFt, At: input.Since(),
		Phrase: contract.PhraseOf(m.levelWords(ctx, input, alerted.ClimbFt, true))}
	timers := cancelOutstanding(state)
	elements := []contract.Element{m.levelElement(ctx, input, alerted.ClimbFt)}
	if alerted.Cancelled {
		elements = append([]contract.Element{contract.Actionless(contract.ElementCancelApproach)}, elements...)
	}
	if state.Approach != nil {
		rec.Add(eventMissedApproach, missedApproach{Runway: state.Approach.Runway, Cancelled: true})
	} else {
		oweOverGround(rec, state, previousLevel(state), alerted.ClimbFt)
		if before := state.Assigned; before != nil && !before.Orbit {
			assignment.HeadingDeg, assignment.HeadingTrueDeg = before.HeadingDeg, before.HeadingTrueDeg
			assignment.HeadingKept = true
		}
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	return rec.instruct(input, alertCategory(alerted.Again, true), words, elements,
		append(timers, readbacks.Arm(assignment.ID, input.Since()))...)
}

// navigatedHere is an aircraft going where this position pointed it rather than
// where something published does: on a heading, on the turn onto final, or on
// its way direct to the fix its approach is begun at. One cleared for a visual
// keeps clear by sight, and one sent to another position is theirs to navigate.
func (m *Module) navigatedHere(ctx context.Context, state State, input contract.Input) bool {
	if state.HandedTo != "" {
		return false
	}
	cleared := state.Approach
	if cleared == nil {
		return state.Vectoring != nil || state.Assigned != nil && state.Assigned.HeadingDeg > 0
	}
	if !cleared.OffRoute {
		return false
	}
	if cleared.From == "" {
		return !m.onClearedFinal(ctx, state, input)
	}
	procedure, found := m.vectoredProcedure(ctx, input, Vectoring{Runway: cleared.Runway, Ident: cleared.Ident})
	if !found {
		return false
	}
	_, on, placed := m.onApproachPath(ctx, input, cleared.Runway, procedure)
	return placed && !on
}

// vectoringMinimum is the lowest altitude above the sea this position would give
// the aircraft on the way it is going: over the ground there, and over the
// sector it is in. Zero where neither says.
func (m *Module) vectoringMinimum(ctx context.Context, state State, input contract.Input) int {
	soon, _ := m.wayAhead(ctx, state, input)
	minimumFt := m.lowestAhead(ctx, state, input, soon)
	if m.belowSectors(ctx, input) {
		return minimumFt
	}
	ownship := input.World.Ownship
	airport := m.airportFor(ctx, input)
	if sector, inside := airport.SafeAltitudeAt(ownship.LatitudeDeg, ownship.LongitudeDeg); inside {
		minimumFt = max(minimumFt, roundUpHundred(sector))
	}
	return minimumFt
}

// climbTo is the level an alert climbs to: one that clears the minimum, and
// never one the aircraft is above.
func (m *Module) climbTo(ctx context.Context, input contract.Input, minimumFt int) int {
	ownship := input.World.Ownship
	level := m.raisedOver(ctx, input, roundUpHundred(int(math.Ceil(ownship.AltitudeFtMSL))), minimumFt)
	airport := m.airportFor(ctx, input)
	reads := ownship.ReadoutFt(airport.FlightLevel(float64(level)))
	return max(level, roundUpHundred(int(math.Ceil(reads))))
}

// groundAhead checks this aircraft against the ground ahead of it. The first
// check ignores runways, which can only find more; where the aircraft is
// landing is worked out only when something is close.
func (m *Module) groundAhead(ctx context.Context, state State, input contract.Input) contract.TerrainFound {
	watch := contract.TerrainWatch{Aircraft: input.World.Ownship, Path: turningPath(state, input)}
	if assigned, known := assignedLevel(state); known && (state.Approach == nil || !m.onClearedFinal(ctx, state, input)) {
		field := m.airportFor(ctx, input)
		watch.LevelFt = input.World.Ownship.AboveSeaFt(float64(assigned), field.FlightLevel(float64(assigned)))
	}
	found := watch.Look(ctx, m.terrain)
	if found.Verdict != contract.TerrainUnsafe && found.Verdict != contract.TerrainClose {
		return found
	}
	if runway, landing := m.landingHere(ctx, state, input); landing {
		on, _, placed := m.terrainRunway(ctx, input, input.Station.Facility, runway)
		if !placed {
			// Without its runway a landing looks like the ground coming up.
			return contract.TerrainFound{}
		}
		watch.Runway, watch.Landing = &on, true
		looked := watch.Look(ctx, m.terrain)
		if looked.Verdict != contract.TerrainUnsafe {
			return looked
		}
		// It may be landing on a parallel to the runway it was given.
		over, lined, _ := m.terrainRunway(ctx, input, input.Station.Facility, "")
		if !lined {
			return looked
		}
		watch.Runway = &over
		return watch.Look(ctx, m.terrain)
	}
	ours := m.navigatedHere(ctx, state, input)
	for _, icao := range m.fieldsBeside(ctx, input) {
		here := strings.EqualFold(icao, input.Station.Facility)
		if ours && !here {
			// On a vector past it, and not landing there.
			continue
		}
		on, lined, placed := m.terrainRunway(ctx, input, icao, "")
		if !placed {
			return contract.TerrainFound{}
		}
		// This near the field and lined up with one of its runways it is
		// landing, whether or not anybody here cleared it to.
		watch.Runway, watch.Landing = &on, !here || lined
		looked := watch.Look(ctx, m.terrain)
		if looked.Verdict != contract.TerrainUnsafe {
			return looked
		}
		found = looked
	}
	return found
}

// turningPath is the way round a turn this position has just given, and nil for
// an aircraft flying straight: on its heading, or not yet turning when it has
// had the time to begin.
func turningPath(state State, input contract.Input) contract.Path {
	ownship := input.World.Ownship
	heading := flownHeading(state, input)
	if math.Abs(angleBetween(heading, flownTrack(ownship))) <= onHeadingDeg {
		return nil
	}
	if given := state.Assigned; given == nil || input.Since().Sub(given.At) > settleWindow &&
		state.Straight != nil && input.Since().Sub(state.Straight.Since) > settleWindow {
		return nil
	}
	return ownship.Vectored(heading)
}

// landingHere is the runway this aircraft is coming down to here: the one it is
// cleared for an approach to, or the one it is already on the final of, for the
// approach it is expecting.
func (m *Module) landingHere(ctx context.Context, state State, input contract.Input) (runway string, landing bool) {
	if state.Approach != nil {
		return state.Approach.Runway, true
	}
	if passing(state, input.Station.Facility) {
		return "", false
	}
	var procedure contract.Procedure
	if vectoring := state.Vectoring; vectoring != nil {
		runway = vectoring.Runway
		procedure, _ = m.vectoredProcedure(ctx, input, *vectoring)
	} else {
		procedure, runway, _ = m.expectedFor(ctx, state, input, state.Runway)
	}
	if curvedFinal(procedure) {
		if state.Vectoring != nil {
			return "", false
		}
		_, on, _ := m.onApproachPath(ctx, input, runway, procedure)
		return runway, on
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	return runway, drawn && f.aligned(input.World.Ownship)
}

// fieldsBeside is the fields this aircraft may be landing at or taking off from
// without anybody here having cleared it to: this one and the nearest others
// within nearRunwayNM, and the one it is going to, whose final is longer.
func (m *Module) fieldsBeside(ctx context.Context, input contract.Input) []string {
	ownship := input.World.Ownship
	var out []string
	field := m.airportFor(ctx, input)
	if here := field.Position(); here.Usable() && here.DistanceNM(ownship.Position()) <= nearRunwayNM {
		out = append(out, input.Station.Facility)
	}
	add := func(icao string) {
		for _, known := range append(out, input.Station.Facility) {
			if strings.EqualFold(known, icao) {
				return
			}
		}
		if icao != "" {
			out = append(out, icao)
		}
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found && m.airports != nil {
			if bound, found, err := m.airports.Airport(ctx, plan.Destination); err == nil && found {
				if there := bound.Position(); there.DistanceNM(ownship.Position()) <= towerHandoffNM {
					add(plan.Destination)
				}
			}
		}
	}
	if m.nearby != nil {
		if near, err := m.nearby.Near(ctx, ownship.Position(), nearRunwayNM); err == nil && len(near) > 0 {
			add(near[0].ICAO)
		}
	}
	return out
}

// terrainRunway is a runway of a field in the shape the terrain watch reads:
// the one named, or with none named the one the aircraft is lined up with, and
// otherwise the one with the end nearest it. Of two parallels it is the one
// whose centreline is nearer.
func (m *Module) terrainRunway(ctx context.Context, input contract.Input, icao, named string) (runway contract.TerrainRunway, lined, placed bool) {
	if m.surfaces == nil || m.airports == nil {
		return contract.TerrainRunway{}, false, false
	}
	field, known, err := m.airports.Airport(ctx, icao)
	if err != nil || !known {
		return contract.TerrainRunway{}, false, false
	}
	surface, found, err := m.surfaces.Surface(ctx, icao)
	if err != nil || !found {
		return contract.TerrainRunway{}, false, false
	}
	ownship := input.World.Ownship
	nearestNM := math.Inf(1)
	for _, pavement := range surface.Runways {
		if len(pavement.Ends) != 2 {
			continue
		}
		for i, end := range pavement.Ends {
			candidate := contract.TerrainRunway{Threshold: end.Position(), End: pavement.Ends[1-i].Position(), ElevationFt: field.ElevationFt}
			if named != "" {
				if contract.NormalizeRunway(end.Ident) == contract.NormalizeRunway(named) {
					return candidate, false, true
				}
				continue
			}
			miles, onIt := candidate.Lined(ownship)
			if !onIt {
				ownshipPosition := ownship.Position()
				miles = ownshipPosition.DistanceNM(end.Position())
			}
			if onIt == lined && miles < nearestNM || onIt && !lined {
				runway, nearestNM, lined = candidate, miles, onIt
			}
		}
	}
	return runway, lined, !math.IsInf(nearestNM, 1)
}

// terrainAlertWords is the alert in the words of the field's state. minimumFt is
// the lowest altitude on the way an aircraft is being vectored, and zero for any
// other: on a published route it is the one published there, which this position
// does not have.
func terrainAlertWords(callsign string, field contract.Airport, minimumFt, climbFt int, cancelling bool, altimeter contract.Words) contract.Words {
	var parts []contract.Words
	switch standard := field.Standard(); standard {
	case contract.StandardCanada:
		// NAV CANADA, IFR Phraseology.
		if climbFt > 0 {
			parts = []contract.Words{line("terrain_warning_safe_altitude", "level", levelPhrase(climbFt, field))}
			break
		}
		parts = []contract.Words{line("low_altitude_alert_verify"), altimeter}
	case contract.StandardUK, contract.StandardICAO:
		// CAP 413 5.10; Doc 4444 12.6.1.2 with the climb and 12.6.1.1 without.
		switch {
		case climbFt > 0:
			parts = []contract.Words{line("terrain_alert_instruction", "instruction", assignWords(verbClimb, climbFt, field)), altimeter}
		case standard == contract.StandardUK:
			parts = []contract.Words{line("terrain_alert"), altimeter}
		default:
			parts = []contract.Words{line("low_altitude_warning"), altimeter}
		}
	default:
		// FAA JO 7110.65 2-1-6 has neither an altimeter nor a climb in it; the
		// level is this position's instruction on top of it.
		parts = []contract.Words{line("low_altitude_alert")}
		if minimumFt > 0 {
			parts = append(parts, line("minimum_vectoring_altitude_area", "level", spokenAltitude(minimumFt)))
		}
		if climbFt > 0 {
			parts = append(parts, assignWords(verbClimb, climbFt, field))
		}
	}
	if cancelling {
		parts = append(parts, line("cancel_approach"))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// alertAltimeter is the field's own setting from a fresh report, in the unit
// it reported, or nothing where there is none: "Ottawa altimeter three zero
// one two" in Canada, "QNH is one zero one three" under Doc 4444 and "QNH one
// zero one three" in the UK and with a climb. An aircraft at the flight
// levels, or told to climb to one, has the standard setting and gets none.
func (m *Module) alertAltimeter(ctx context.Context, input contract.Input, climbFt int) contract.Words {
	field := m.airportFor(ctx, input)
	if field.FlightLevel(max(float64(climbFt), input.World.Ownship.AltitudeFtMSL)) {
		return nil
	}
	observation, fresh := m.observed(ctx, input)
	if !fresh {
		return nil
	}
	city := strings.TrimSpace(field.City)
	switch {
	case observation.AltimeterUnit == contract.PressureHPa && observation.AltimeterHPa > 0 &&
		field.Standard() == contract.StandardICAO && climbFt == 0:
		return line("qnh_is", "digits", digits(strconv.Itoa(int(math.Round(observation.AltimeterHPa)))))
	case observation.AltimeterUnit != contract.PressureHPa && observation.AltimeterInHg > 0 &&
		field.Standard() == contract.StandardCanada && city != "":
		return line("place_altimeter", "place", contract.TitleWords(city),
			"digits", digits(fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100)))))
	}
	words, _, _ := m.altimeterReading(ctx, input)
	return words
}

// terrainAnswered handles the pilot's answer to the alert: "checking
// altitude", "climbing". Once the pilot says action is being taken no further
// alert is due (2-1-6). The answer is not taken for a wrong readback of an
// instruction still waiting for one, but does count where it reads one back
// correctly. The climb's own readback is checked like any other. taken is
// false where the transmission still has to be handled as usual.
func (m *Module) terrainAnswered(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input,
	interpreted intent) (outcome contract.Outcome, taken bool, err error) {
	alert := state.TerrainAlert
	if alert == nil || alert.Answered || input.Since().Sub(alert.At) > terrainAnswerWithin {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventTerrainAnswered, struct{}{})
	climbing := assignmentID(state.Assigned) == alert.ID
	if interpreted != intentReadback && interpreted != intentOffProcedure || climbing && interpreted == intentReadback {
		return contract.Outcome{}, false, nil
	}
	owed, text := "", ""
	switch {
	case awaitingReadback(state):
		owed, text = state.Assigned.ID, state.Assigned.Text
	case outstandingReadback(state):
		owed, text = state.Approach.ID, state.Approach.Text
	}
	if owed != "" && interpreted == intentReadback {
		verdict, err := readback.Check(ctx, readback.Request{
			Model: m.model, Role: contract.RoleApproach, Instruction: readback.Instruction{Text: text},
			Input: input, StateVersion: stateVersion,
		})
		if err != nil {
			return contract.Outcome{}, true, err
		}
		if verdict.Result == readback.Correct {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: owed, ReadBack: true, At: input.Since()})
			outcome, err = rec.Silent("approach_readback_correct", readbacks.Cancel(owed))
			return outcome, true, err
		}
	}
	outcome, err = rec.Silent("approach_terrain_alert_answered")
	return outcome, true, err
}
