package center

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// An aircraft on this frequency about to come too close to the ground.
//
// The alert is a first priority (FAA JO 7110.65 2-1-2, 2-1-6), so a position
// report is looked at for it before anything else, and where it is said it is
// said alone. Traffic due an alert on the same report is called on the next
// one. What counts as too close is the contract's (contract.TerrainWatch). It
// is said once, until the aircraft is clear of the ground again.
//
// What it says depends on who is navigating (ICAO Doc 4444 15.7.4.2). An
// aircraft this position took off its published route (ownWays) is told to climb
// to a level that clears the way it is going, and that is its assigned level
// from then on. Any other is told of the warning and to check its altitude. So
// is one in an emergency: it may have no engines to climb with, and the pilot
// has the say.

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
	// terrainAnswerWithin is how soon after the alert the pilot's next words are
	// taken as the answer to it, and how long nothing here sends the aircraft
	// down.
	terrainAnswerWithin = time.Minute

	// nearFieldNM is how near a field it is bound for an aircraft is taken to be
	// landing there, from whatever side. Further out it is landing only on the
	// final of a runway, lined up with it and within finalNM. A centre works the
	// fields with no tower, and nobody tells it which runway.
	nearFieldNM = 5.0
	finalNM     = 15.0

	// altimeterWithinNM is how far away a field may be and its setting still be
	// the aircraft's (14 CFR 91.121).
	altimeterWithinNM = 100.0
	// altimeterFields is how many of the fields nearest the aircraft are asked
	// for one. Most small fields report no weather.
	altimeterFields = 20
)

// TerrainAlert is the alert this aircraft was given and has not yet flown clear
// of.
type TerrainAlert = contract.TerrainAlert

type terrainAlerted struct {
	contract.TerrainAlerted
	// ClimbFt is the level it was told to climb to, or zero.
	ClimbFt int `json:"climbFt,omitempty"`
}

// sinceAlerted reports an aircraft still too close to the ground and told so
// within the minute: not one to be given a descent.
func (s *State) sinceAlerted(at time.Time) bool {
	return s.TerrainAlert != nil && at.Sub(s.TerrainAlert.At) <= terrainAnswerWithin
}

// terrainAlert says the alert where one is due. Otherwise it ends the last one
// where the aircraft has flown clear of it.
func (m *Module) terrainAlert(ctx context.Context, rec *recorder, state *State, input contract.Input) (contract.Outcome, bool, error) {
	if m.terrain == nil || input.WorldEvent == nil || input.WorldEvent.Kind != contract.WorldPositionReport {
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
	alerted := terrainAlerted{TerrainAlerted: due}
	ownship := input.World.Ownship
	minimum := m.minimumAlong(ctx, input, m.ownWays(ctx, *state, input, int(ownship.AltitudeFtMSL))...)
	if minimum.Known() && state.Emergency == nil {
		alerted.ClimbFt = levelOver(ownship, max(minimum.AltitudeFt, int(math.Ceil(ownship.AltitudeFtMSL))))
	}
	rec.Add(eventTerrainAlert, alerted)
	words := terrainAlertWords(input.Flight.Callsign, input.Station.Standard(), minimum, alerted.ClimbFt,
		m.alertAltimeter(ctx, input, alerted.ClimbFt))
	advisory, instruction := contract.CategorySafetyAlert, contract.CategorySafetyAlert
	if again {
		advisory, instruction = contract.CategoryAdvisory, contract.CategoryInstruction
	}
	if alerted.ClimbFt == 0 {
		outcome, err := rec.speak(input, advisory, words)
		return standsUntilNext(again, input, outcome), true, err
	}
	// The instruction alone is what is read back, reminded and corrected, as it
	// is for a traffic alert.
	elements, timers := m.levelOverGround(rec, *state, input, alerted.ClimbFt, contract.PhraseOf(address(input.Flight.Callsign,
		then(assignWords(verbClimb, alerted.ClimbFt, input.Station.Standard()), "."))))
	outcome, err := rec.instruct(input, instruction, words, elements,
		append(timers, readbacks.Arm(input.TransmissionID(), input.Since()))...)
	return standsUntilNext(again, input, outcome), true, err
}

// standsUntilNext lets an alert given again wait for the channel until the next is due.
func standsUntilNext(again bool, input contract.Input, outcome contract.Outcome) contract.Outcome {
	if again && outcome.Transmission != nil {
		outcome.Transmission.StaleAt = input.Since().Add(alertedAgainAfter)
	}
	return outcome
}

// groundAhead is this aircraft against the ground ahead of it.
//
// Looked at first with no runway, which only ever sees more: the field is found
// out about for the few that something is close to.
func (m *Module) groundAhead(ctx context.Context, state State, input contract.Input) contract.TerrainFound {
	ownship := input.World.Ownship
	if !ownship.OnGround && ownship.AltitudeFtMSL+min(ownship.VerticalSpeedFpm, 0) >= highestMinimumFt {
		// Above everything for the minute it looks at, and nothing is asked.
		return contract.TerrainFound{Verdict: contract.TerrainClear}
	}
	watch := contract.TerrainWatch{Aircraft: ownship}
	switch {
	case state.DescendVia:
		watch.LevelFt = aboveSea(ownship, state.DescendViaFt)
	case state.Assigned != nil:
		watch.LevelFt = aboveSea(ownship, state.Assigned.AltitudeFt)
	}
	found := watch.Look(ctx, m.terrain)
	if found.Verdict != contract.TerrainUnsafe && found.Verdict != contract.TerrainClose {
		return found
	}
	for _, field := range m.fieldsAround(ctx, state, input) {
		runway, landing, placed := m.runwayOf(ctx, input, field)
		if !placed {
			if !field.known && !within(ownship, field.Airport, nearFieldNM) {
				continue
			}
			// Without its runway a landing there looks like the ground coming up.
			return contract.TerrainFound{}
		}
		watch.Runway, watch.Landing = &runway, landing
		looked := watch.Look(ctx, m.terrain)
		if looked.Verdict != contract.TerrainUnsafe {
			return looked
		}
		found = looked
	}
	return found
}

// fieldAround is a field near enough for the aircraft to be landing at it or
// taking off from it.
type fieldAround struct {
	contract.Airport
	// bound is the field it is going to land at, as far as this position knows,
	// and known one this flight names, rather than only the nearest there is.
	bound, known bool
}

// fieldsAround is the fields within finalNM that this aircraft has any business
// with: the one it is going to in an emergency, its destination, the one it left,
// and the nearest there is, which is where an aircraft that filed nothing is
// landing.
func (m *Module) fieldsAround(ctx context.Context, state State, input contract.Input) []fieldAround {
	if m.airports == nil {
		return nil
	}
	var out []fieldAround
	add := func(icao string, bound, known bool) {
		for i := range out {
			if out[i].ICAO == icao {
				return
			}
		}
		if icao == "" {
			return
		}
		field, found, err := m.airports.Airport(ctx, icao)
		if err == nil && found && within(input.World.Ownship, field, finalNM) {
			out = append(out, fieldAround{field, bound, known})
		}
	}
	if diverting(state) {
		add(state.Emergency.Airport, true, true)
	}
	destination := m.destination(ctx, input)
	add(destination, true, true)
	for _, icao := range m.origins(ctx, input) {
		add(icao, false, true)
	}
	if m.nearby != nil {
		if near, err := m.nearby.Near(ctx, input.World.Ownship.Position(), finalNM); err == nil && len(near) > 0 {
			add(near[0].ICAO, destination == "", false)
		}
	}
	return out
}

// runwayOf is the runway of a field this aircraft is lined up with, of two
// parallels the one whose centreline is nearer, and otherwise the one with the end
// nearest it; and whether it is landing on it: lined up, or near a field it is
// bound for. Lined up counts at any field once it is that near, because pilots
// land where they did not file. Not placed is a field with no diagram.
func (m *Module) runwayOf(ctx context.Context, input contract.Input, field fieldAround) (runway contract.TerrainRunway, landing, placed bool) {
	if m.surfaces == nil {
		return contract.TerrainRunway{}, false, false
	}
	surface, found, err := m.surfaces.Surface(ctx, field.ICAO)
	if err != nil || !found {
		return contract.TerrainRunway{}, false, false
	}
	ownship := input.World.Ownship
	nearestNM, lined := math.Inf(1), false
	for _, pavement := range surface.Runways {
		if len(pavement.Ends) != 2 {
			continue
		}
		for i, end := range pavement.Ends {
			candidate := contract.TerrainRunway{
				Threshold: end.Position(), End: pavement.Ends[1-i].Position(), ElevationFt: field.ElevationFt}
			miles, onIt := candidate.Lined(ownship)
			ownshipPosition := ownship.Position()
			onIt = onIt && ownshipPosition.DistanceNM(candidate.Threshold) <= finalNM
			if !onIt {
				miles = candidate.Threshold.DistanceNM(ownship.Position())
			}
			if onIt == lined && miles < nearestNM || onIt && !lined {
				runway, nearestNM, lined = candidate, miles, onIt
			}
		}
	}
	if lined {
		return runway, field.bound || within(ownship, field.Airport, nearFieldNM), true
	}
	return runway, field.bound && nearestNM <= nearFieldNM, !math.IsInf(nearestNM, 1)
}

// terrainAlertWords is the alert in the words of this station's state, with the
// climb for an aircraft this position is navigating. minimum is the lowest
// altitude over the way it is going, and unknown for any other aircraft: on a
// published route the minimum is the one published there, which this position
// does not have.
func terrainAlertWords(callsign string, standard contract.Standard, minimum contract.TerrainMinimum, climbFt int, altimeter contract.Words) contract.Words {
	least := spokenThousands((minimum.AltitudeFt + 99) / 100 * 100)
	var parts []contract.Words
	switch standard {
	case contract.StandardCanada:
		// NAV CANADA, IFR Phraseology.
		if climbFt > 0 {
			parts = []contract.Words{line("terrain_warning_safe_altitude", "level", spokenAltitude(climbFt))}
			break
		}
		parts = []contract.Words{line("low_altitude_alert_verify"), altimeter}
		if minimum.Known() {
			parts = append(parts, line("minimum_ifr_altitude", "level", least))
		}
	case contract.StandardUK, contract.StandardICAO:
		// CAP 413 5.10; Doc 4444 12.6.1.2 with the climb and 12.6.1.1 without.
		switch {
		case climbFt > 0:
			parts = []contract.Words{line("terrain_alert_instruction", "instruction", assignWords(verbClimb, climbFt, standard)), altimeter}
		case standard == contract.StandardUK:
			parts = []contract.Words{line("terrain_alert"), altimeter}
		default:
			parts = []contract.Words{line("low_altitude_warning"), altimeter}
		}
	default:
		// FAA JO 7110.65 2-1-6, which has no altimeter in it, and no climb
		// either: the level is this position's instruction on top of it.
		parts = []contract.Words{line("low_altitude_alert")}
		if minimum.Known() {
			parts = append(parts, line("minimum_ifr_altitude_area", "level", least))
		}
		if climbFt > 0 {
			parts = append(parts, assignWords(verbClimb, climbFt, standard))
		}
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// alertAltimeter is the setting reported at the nearest field with a fresh
// report, in the unit it reported, or nothing where there is none: "Ottawa
// altimeter three zero one two" in Canada, "QNH is one zero one three" under Doc
// 4444 and "QNH one zero one three" in the UK and with a climb. Nor is it said
// to an aircraft at the flight levels, or told to climb to one, which has the
// standard setting.
func (m *Module) alertAltimeter(ctx context.Context, input contract.Input, climbFt int) contract.Words {
	standard := input.Station.Standard()
	if max(float64(climbFt), input.World.Ownship.AltitudeFtMSL) >= flightLevelFloorFt {
		return nil
	}
	field, observation, found := m.nearestWeather(ctx, input)
	if !found {
		return nil
	}
	if observation.AltimeterUnit == contract.PressureHPa {
		if standard == contract.StandardICAO && climbFt == 0 && observation.AltimeterHPa > 0 {
			return line("qnh_is", "digits", digits(strconv.Itoa(int(math.Round(observation.AltimeterHPa)))))
		}
	} else if standard == contract.StandardCanada && observation.AltimeterInHg > 0 {
		return line("place_altimeter", "place", m.fieldWords(ctx, field),
			"digits", digits(fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100)))))
	}
	return pressureWords(observation)
}

// nearestWeather is the nearest field with a fresh pressure report near enough
// to set an altimeter by.
func (m *Module) nearestWeather(ctx context.Context, input contract.Input) (string, contract.Observation, bool) {
	if m.weather == nil {
		return "", contract.Observation{}, false
	}
	var fields []string
	if m.nearby != nil {
		if near, err := m.nearby.Near(ctx, input.World.Ownship.Position(), altimeterWithinNM); err == nil {
			for _, field := range near[:min(len(near), altimeterFields)] {
				fields = append(fields, field.ICAO)
			}
		}
	}
	if destination := m.destination(ctx, input); destination != "" && m.airports != nil {
		if field, found, err := m.airports.Airport(ctx, destination); err == nil && found &&
			within(input.World.Ownship, field, altimeterWithinNM) {
			fields = append(fields, destination)
		}
	}
	for _, field := range fields {
		observation, found, err := m.weather.Observed(ctx, field)
		if err == nil && found && !observation.ObservedAt.IsZero() &&
			input.OccurredAt.Sub(observation.ObservedAt) <= observationGood && pressureWords(observation) != nil {
			return field, observation, true
		}
	}
	return "", contract.Observation{}, false
}

// terrainAnswered is the pilot's answer to the alert: "checking altitude",
// "climbing". It owes this position nothing more (2-1-6: once the pilot says
// action is being taken, no further alerts), and it is not a readback of
// whatever instruction is still waiting for one, unless it turns out to be. The
// climb is an instruction like any other, and its readback is checked as one.
// taken is false where what was said is something else altogether.
func (m *Module) terrainAnswered(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, interpreted intent) (outcome contract.Outcome, taken bool, err error) {
	alert := state.TerrainAlert
	if alert == nil || alert.Answered || input.Since().Sub(alert.At) > terrainAnswerWithin {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventTerrainAnswered, struct{}{})
	climbing := state.Assigned != nil && state.Assigned.ID == alert.ID
	if interpreted != intentReadback && interpreted != intentOffProcedure || climbing && interpreted == intentReadback {
		return contract.Outcome{}, false, nil
	}
	if owed, waiting := state.unread(); waiting && interpreted == intentReadback {
		verdict, err := readback.Check(ctx, readback.Request{
			Model: m.model, Role: contract.RoleCenter,
			Instruction:  readback.Instruction{Text: owed.Text},
			Input:        input,
			StateVersion: stateVersion,
		})
		if err != nil {
			return contract.Outcome{}, true, err
		}
		if verdict.Result == readback.Correct {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: owed.ID, ReadBack: true})
			outcome, err = rec.Silent("center_readback_correct", readbacks.Cancel(owed.ID))
			return outcome, true, err
		}
	}
	outcome, err = rec.Silent("center_terrain_alert_answered")
	return outcome, true, err
}

// unread is the instruction still waiting for its readback, the newest where
// there are several.
func (s *State) unread() (Instruction, bool) {
	var waiting []Instruction
	if s.DirectClearance != nil && !s.DirectClearance.ReadBack {
		waiting = append(waiting, *s.DirectClearance)
	}
	if s.ArrivalClearance != nil && !s.ArrivalClearance.ReadBack {
		waiting = append(waiting, *s.ArrivalClearance)
	}
	if s.Assigned != nil && !s.Assigned.ReadBack {
		waiting = append(waiting, Instruction{ID: s.Assigned.ID, Phrase: s.Assigned.Phrase})
	}
	for _, owed := range waiting {
		if owed.ID == s.LastIssued {
			return owed, true
		}
	}
	if len(waiting) == 0 {
		return Instruction{}, false
	}
	return waiting[0], true
}
