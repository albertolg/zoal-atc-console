package tower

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
// The alert is a first priority (FAA JO 7110.65 2-1-2, 2-1-6), so each position
// report is checked for it before anything else, and the alert is said alone:
// everything else is worked on the next report. contract.TerrainWatch decides
// what is too close. An alert that played is said once, until the aircraft is clear of
// the ground again.

// TerrainAlert is the alert this aircraft was given and has not yet flown clear
// of.
type TerrainAlert struct {
	// ID is the transmission, and At when it was decided.
	ID string    `json:"id"`
	At time.Time `json:"at"`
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

// maxTerrainAlertAttempts is how often one alert is sent where the cockpit
// reports it never played, one on each report. After that it is given again every
// alertedAgainAfter.
const maxTerrainAlertAttempts = 2

// alertedAgainAfter is how long after the last try one that has still not played is
// given again while the ground is ahead. It is said in turn: a cockpit that cannot
// speak would otherwise put it ahead of everybody each time. One still waiting for the
// channel when the next is due is not said.
const alertedAgainAfter = 30 * time.Second

// terrainAnswerWithin is how soon after the alert the pilot's next words are
// taken as the answer to it.
const terrainAnswerWithin = time.Minute

// givenAgain is an alert that did not play in any of its tries, and is due once more.
func (a *TerrainAlert) givenAgain(at time.Time) bool {
	return a != nil && a.Unheard && a.Attempts >= maxTerrainAlertAttempts && at.Sub(a.At) >= alertedAgainAfter
}

// terrainAlert says the alert where one is due. Otherwise it returns the event
// that ends the last one, where the aircraft has flown clear of it.
func (m *Module) terrainAlert(ctx context.Context, state State, input contract.Input) (outcome contract.Outcome, said bool, cleared []contract.DomainEvent, err error) {
	if m.terrain == nil || !input.OnFrequency() || handedOnHere(state, input) {
		return contract.Outcome{}, false, nil, nil
	}
	found := m.groundAhead(ctx, state, input)
	standing := state.TerrainAlert
	again := standing.givenAgain(input.Since())
	rec := &recorder{}
	if found.Verdict == contract.TerrainClear && standing != nil {
		rec.Add(eventTerrainCleared, struct{}{})
		return contract.Outcome{}, false, rec.Events, rec.Err
	}
	if found.Verdict != contract.TerrainUnsafe ||
		(standing != nil && !again && !(standing.Unheard && standing.Attempts < maxTerrainAlertAttempts)) {
		return contract.Outcome{}, false, nil, nil
	}
	alert := TerrainAlert{ID: input.TransmissionID(), At: input.Since(), Attempts: 1}
	if standing != nil {
		alert.Attempts = min(standing.Attempts+1, maxTerrainAlertAttempts)
	}
	rec.Add(eventTerrainAlert, terrainAlerted{
		Alert: alert, InSeconds: int(found.After.Seconds()),
		AboveFt: int(math.Round(found.AboveFt)), GroundFt: int(math.Round(found.GroundFt)),
	})
	category := contract.CategorySafetyAlert
	if again {
		category = contract.CategoryAdvisory
	}
	outcome, err = rec.speak(input, category,
		terrainAlertWords(input.Flight.Callsign, m.standard(ctx, input), m.alertAltimeter(ctx, input)))
	if again && outcome.Transmission != nil {
		outcome.Transmission.StaleAt = input.Since().Add(alertedAgainAfter)
	}
	return outcome, true, nil, err
}

// handedOnHere reports an aircraft sent on to a position on this same channel.
// That position gives the terrain warning, or the aircraft would be warned
// twice on one frequency.
func handedOnHere(state State, input contract.Input) bool {
	return state.HandedTo != "" && state.HandedToHz != 0 && state.HandedToHz == input.Station.FrequencyHz
}

// groundAhead is this aircraft against the ground ahead of it, for the runway
// this position has it on. One too low for that runway may be landing on its
// parallel, so it is checked again for the runway it is lined up with.
func (m *Module) groundAhead(ctx context.Context, state State, input contract.Input) contract.TerrainFound {
	watch, placed := m.terrainWatch(ctx, state, input)
	if !placed {
		return contract.TerrainFound{}
	}
	found := watch.Look(ctx, m.terrain)
	if found.Verdict != contract.TerrainUnsafe || !watch.Landing {
		return found
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return found
	}
	over, lined := linedRunway(surface, input.World.Ownship)
	if !lined {
		return found
	}
	over.ElevationFt = watch.Runway.ElevationFt
	watch.Runway = &over
	return watch.Look(ctx, m.terrain)
}

// linedRunway is the runway the aircraft is lined up with, and of two parallels
// the one whose centreline is nearer.
func linedRunway(surface contract.Surface, ownship contract.AircraftState) (contract.TerrainRunway, bool) {
	best, bestNM := contract.TerrainRunway{}, math.Inf(1)
	for _, runway := range surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		for i, end := range runway.Ends {
			candidate := contract.TerrainRunway{Threshold: end.Position(), End: runway.Ends[1-i].Position()}
			if besideNM, lined := candidate.Lined(ownship); lined && besideNM < bestNM {
				best, bestNM = candidate, besideNM
			}
		}
	}
	return best, !math.IsInf(bestNM, 1)
}

// terrainWatch is this aircraft as the contract looks at it. An airborne
// aircraft counts as landing here unless it is a departure. A field with no
// diagram or no elevation is not watched, because without its runway a landing
// looks like a descent into the ground.
func (m *Module) terrainWatch(ctx context.Context, state State, input contract.Input) (contract.TerrainWatch, bool) {
	surface, issue := m.field(ctx, input)
	elevation, known := m.fieldElevation(ctx, input)
	if issue != "" || !known {
		return contract.TerrainWatch{}, false
	}
	landing := !departing(state)
	runway, found := contract.TerrainRunway{}, false
	if landing {
		runway, found = landingRunway(surface, state)
	}
	if !found {
		runway, found = nearestRunway(surface, input.World.Ownship.Position())
	}
	runway.ElevationFt = elevation
	return contract.TerrainWatch{Aircraft: input.World.Ownship, Runway: &runway, Landing: landing}, found
}

// landingRunway is the runway this position has the arrival on.
func landingRunway(surface contract.Surface, state State) (contract.TerrainRunway, bool) {
	said := state.ExpectedRunway
	switch {
	case state.Clearance != nil:
		said = state.Clearance.Runway
	case state.Continuing != nil:
		said = state.Continuing.Runway
	case state.WentAroundFrom != "":
		said = state.WentAroundFrom
	}
	on, resolved := runwayFor(surface, State{}, said, "")
	if !resolved {
		return contract.TerrainRunway{}, false
	}
	threshold, far, ok := thresholdAndEnd(on)
	return contract.TerrainRunway{Threshold: threshold.Position(), End: far.Position()}, ok
}

// nearestRunway is the runway with the end nearest a point, landed on from that
// end.
func nearestRunway(surface contract.Surface, at geo.Point) (contract.TerrainRunway, bool) {
	nearest, nearestNM := contract.TerrainRunway{}, math.Inf(1)
	for _, runway := range surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		for i, end := range runway.Ends {
			endPosition := end.Position()
			if miles := endPosition.DistanceNM(at); miles < nearestNM {
				nearest, nearestNM = contract.TerrainRunway{
					Threshold: end.Position(), End: runway.Ends[1-i].Position(),
				}, miles
			}
		}
	}
	return nearest, !math.IsInf(nearestNM, 1)
}

// terrainAnswered is the pilot's answer to the alert: "checking altitude",
// "climbing". It needs no reply (2-1-6: once the pilot says action is being
// taken, no further alerts). It is not taken as a readback of an outstanding
// clearance unless it matches one. taken is false where the pilot said
// something else.
func (m *Module) terrainAnswered(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, interpreted intent) (outcome contract.Outcome, taken bool, err error) {
	alert := state.TerrainAlert
	if alert == nil || alert.Answered || input.Since().Sub(alert.At) > terrainAnswerWithin {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventTerrainAnswered, struct{}{})
	if interpreted != intentReadback && interpreted != intentOffProcedure {
		return contract.Outcome{}, false, nil
	}
	if owed := state.Clearance; owed != nil && !owed.ReadBack && interpreted == intentReadback {
		verdict, err := readback.Check(ctx, readback.Request{
			Model: m.model, Role: contract.RoleTower,
			Instruction:  readback.Instruction{Text: owed.Text},
			Input:        input,
			StateVersion: stateVersion,
		})
		if err != nil {
			return contract.Outcome{}, true, err
		}
		if verdict.Result == readback.Correct {
			rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: owed.ID, ReadBack: true})
			outcome, err = rec.Silent("tower_readback_correct", readbacks.Cancel(owed.ID))
			return outcome, true, err
		}
	}
	outcome, err = rec.Silent("tower_terrain_alert_answered")
	return outcome, true, err
}

// terrainAlertWords is the alert in the words of the field's state. Tower
// vectors nobody, so it always has the crew check their altitude, and never
// gives the climb of an aircraft on a radar heading (ICAO Doc 4444 15.7.4.2).
// The minimum altitude some states may add is left out, because an aircraft on
// final is meant to be below it.
func terrainAlertWords(callsign string, standard contract.Standard, altimeter contract.Words) contract.Words {
	switch standard {
	case contract.StandardCanada:
		// NAV CANADA's IFR Phraseology, with the altimeter.
		return address(callsign, then(joined(", ", line("low_altitude_alert_verify"), altimeter), "."))
	case contract.StandardUK:
		// CAP 413 5.10.
		return address(callsign, then(joined(", ", line("terrain_alert"), altimeter), "."))
	case contract.StandardICAO:
		// Doc 4444 12.6.1.1.
		return address(callsign, then(joined(", ", line("low_altitude_warning"), altimeter), "."))
	default:
		// FAA JO 7110.65 2-1-6, which has no altimeter in it.
		return address(callsign, then(line("low_altitude_alert"), "."))
	}
}

// alertAltimeter is the field's own setting in the unit it reported, or nothing
// where there is no fresh report: "Ottawa altimeter three zero one two" in
// Canada, "QNH is one zero one three" under Doc 4444 and "QNH one zero one
// three" in the UK.
func (m *Module) alertAltimeter(ctx context.Context, input contract.Input) contract.Words {
	if m.weather == nil || input.Station.Facility == "" {
		return nil
	}
	observation, found, err := m.weather.Observed(ctx, input.Station.Facility)
	if err != nil || !found || observation.ObservedAt.IsZero() ||
		input.OccurredAt.Sub(observation.ObservedAt) > staleObservation {
		return nil
	}
	field, _ := m.airport(ctx, input)
	if observation.AltimeterUnit == contract.PressureHPa {
		if observation.AltimeterHPa <= 0 {
			return nil
		}
		key := "qnh_is"
		if field.Standard() == contract.StandardUK {
			key = "qnh"
		}
		return line(key, "digits", digits(strconv.Itoa(int(math.Round(observation.AltimeterHPa)))))
	}
	if observation.AltimeterInHg <= 0 {
		return nil
	}
	setting := digits(fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100))))
	if city := strings.TrimSpace(field.City); city != "" && field.Standard() == contract.StandardCanada {
		return line("place_altimeter", "place", contract.TitleWords(city), "digits", setting)
	}
	return line("altimeter", "digits", setting)
}

// runwayHeadingClears reports that the ground allows an aircraft going around
// to be kept on the runway heading.
//
// "Fly runway heading" is a heading this position assigns, so keeping it clear
// of the ground is this position's responsibility (ICAO Doc 4444 8.6.5.2; FAA
// JO 7110.65 5-6-1). A go-around starts below any minimum, so the test is
// whether climbing at the least a procedure allows reaches the minimum for the
// whole path by the end of it. Only the terrain mesh can say no: the coarse
// grid gives one number for a wide area and would refuse every field near a
// mountain.
func (m *Module) runwayHeadingClears(ctx context.Context, state State, input contract.Input) bool {
	if m.terrain == nil {
		return true
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return true
	}
	on, resolved := runwayFor(surface, state, saidRunway(state), m.inUseFor(ctx, input, false))
	if !resolved {
		return true
	}
	threshold, far, ok := thresholdAndEnd(on)
	field, known := m.airport(ctx, input)
	if !ok || !known || len(field.Approaches(on.spoken)) == 0 {
		// Nothing is published to fly instead.
		return true
	}
	ownship := input.World.Ownship
	thresholdPosition := threshold.Position()
	course := thresholdPosition.BearingTo(far.Position())
	minimum, err := m.terrain.Minimum(ctx, contract.TerrainQuery{
		Path:    ownship.Vectored(course).For(contract.UnplannedVector),
		Country: input.Station.Country, Radar: field.Position(),
	})
	if err != nil || minimum.Basis != contract.TerrainMesh {
		return true
	}
	least := float64(minimum.AltitudeFt)
	return ownship.ClimbedTo(least, contract.UnplannedVector) >= least
}
