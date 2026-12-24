package center

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	// descentFloorFt is the lowest level this position plans an arrival down
	// to. Below it the aircraft belongs to the terminal area and to the
	// approach controller who sequences it, and the speed limit changes.
	descentFloorFt = 10000
)

// descend starts an arrival down without being asked.
//
// An enroute controller plans the descent: it is the one position that knows
// where the aircraft is going and how far it has to lose, and a pilot left to
// ask for every thousand feet is flying the controller's job. Flown into
// Montreal, the pilot asked "when are we expecting lower?" three times and was
// told Center had no information; the descent came only a level at a time, on
// request.
//
// The level is the lowest this position owns over the aircraft, not below ten
// thousand feet, and it is where the aircraft has to be when the terminal
// controller takes it — not at the airport. Into Chicago the three-to-one
// profile was measured to O'Hare itself: "descend and maintain one zero
// thousand" came at ninety miles from FL351, the aircraft was handed to
// Approach at FL245 fifty miles out at 325 knots, and Approach had nowhere to
// put the height (C52). The descent is now planned to reach the level at the
// handoff, along the track the aircraft will fly, with the miles it needs to
// slow to 250 knots before it goes through ten thousand feet.
//
// And it is said as a crossing restriction where the arrival gives a fix to
// cross: "cross PAITN at and maintain one zero thousand" (FAA JO 7110.65
// 4-5-7c). That makes the descent the pilot's to plan and meet, which is what
// a restriction is for; "expedite" is not to be used in lieu of one (4-5-7,
// note 4), and is not this position's tool for an aircraft that started down
// late. An arrival with published restrictions is not descended here: it is
// cleared to descend via them (descend_via.go). Once: an assignment already at
// or below the target is the descent already given, whether this position
// planned it or the pilot asked for it.
func (m *Module) descend(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	plan, planned := m.profileDescent(ctx, state, input)
	if !planned || plan.dueInNM > 0 {
		return contract.Outcome{}, false, nil
	}
	if state.handedOnBy(input.Station.ID) {
		// Sent on: the descent is the next position's to give (C55).
		return contract.Outcome{}, false, nil
	}
	if state.ViaSuspended || len(state.AlertedTracks) > 0 {
		// A safety alert's level stands until the traffic is no factor, and
		// an arrival it suspended is given back by descendVia, not replaced by
		// a plain level. Out of Wuhan the alert said "descend and maintain
		// flight level three two zero immediately" for an A20N at FL304, and
		// two seconds later this said "descend and maintain one zero
		// thousand" — down through it (C59).
		return contract.Outcome{}, false, nil
	}
	if _, lost := m.conflict(ctx, input, plan.targetFt); lost {
		// Every level this position gives is a separated one (5-5-4), and a
		// descent nobody can have yet is given when it can.
		return contract.Outcome{}, false, nil
	}
	assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: plan.targetFt, Crossing: plan.fix, At: input.Since()}
	if plan.fix != "" {
		assignment.Phrase = contract.PhraseOf(crossingWords(input.Flight.Callsign, plan.fix, plan.targetFt, input.Station.Standard()))
	} else {
		assignment.Phrase = contract.PhraseOf(altitudeWords(input.Flight.Callsign, plan.targetFt, false, input.Station.Standard()))
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	if plan.owedFt > 0 {
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: plan.owedFt, OverGround: true})
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input),
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// descentPlan is the descent this position plans for an arrival with no
// published altitudes to descend via.
type descentPlan struct {
	targetFt int
	// owedFt is the rest of the descent, where the ground on the way stops it
	// at targetFt for now (terrain.go).
	owedFt int
	// fix is the arrival fix the level is to be crossed at, or none where the
	// arrival gives no fix near the handoff.
	fix string
	// dueInNM is how many more miles the aircraft can fly before it is told;
	// zero or less is now.
	dueInNM float64
}

const (
	// handoffNM is where the terminal controller takes an arrival, and so
	// where it has to be down at the level: approachRangeNM, the ring the
	// handoff itself is decided on.
	handoffNM = approachRangeNM
	// crossingInsideNM is the closest to the field a fix may be and still be
	// where the centre's descent ends: inside it the terminal controller is
	// already working the aircraft.
	crossingInsideNM = 25.0
	// steepestMilesPerThousandFt is the steepest descent a crossing
	// restriction may ask of a jet: two miles to the thousand feet, about
	// 5,000 feet a minute at 450 knots, with the speedbrakes out.
	//
	// Into Chicago on 28 November ACA252 reached Chicago Center at FL379 about
	// eighteen miles from WYNDE, and was told "cross WYNDE at and maintain one
	// zero thousand": 28,000 feet in eighteen miles. A restriction is the
	// pilot's to plan and meet (FAA JO 7110.65 4-5-7c), and one nobody can
	// meet is a pilot saying "unable" or flying whatever it takes. A
	// controller who has the aircraft too late for it gives the descent
	// plainly and hands the aircraft over high (C93). Late but still able, at
	// up to this, the restriction stands: the pilot plans it.
	steepestMilesPerThousandFt = 2.0
)

// profileDescent is the descent planned for this arrival. planned is false
// where there is no arrival, nothing of this position's below the aircraft, or
// the descent has already been given.
func (m *Module) profileDescent(ctx context.Context, state State, input contract.Input) (descentPlan, bool) {
	if state.DescendVia {
		// Descending via the arrival: its published altitudes are the descent.
		return descentPlan{}, false
	}
	if _, via := m.planArrival(ctx, input); via {
		// An arrival with published altitudes is descended via them, when
		// they are due, and not first given a level of this position's own.
		// Into Chengdu on AKDK6K this said "descend and maintain one zero
		// thousand" two minutes before "descend via the AKDK6K arrival",
		// because the two plans start the descent at different points (C59).
		return descentPlan{}, false
	}
	_, field, _ := m.arrival(ctx, input)
	if field.ICAO == "" || (field.LatitudeDeg == 0 && field.LongitudeDeg == 0) {
		return descentPlan{}, false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	distanceNM := ownshipPosition.DistanceNM(field.Position())
	if distanceNM <= handoffNM {
		// Inside the handoff the arrival is the terminal controller's to bring
		// down, and handing it over is what this position owes it.
		return descentPlan{}, false
	}
	target, owned := m.descentTarget(ctx, input, descentFloorFt)
	if !owned || ownship.AltitudeFtMSL <= float64(target+1000) {
		return descentPlan{}, false
	}
	if standing := state.Assigned; standing != nil && standing.AltitudeFt <= target {
		return descentPlan{}, false
	}
	// Three miles to the thousand feet, the miles flown while the descent is
	// said, read back and started, and the level flight that slows the
	// aircraft to the speed limit on the way through ten thousand feet.
	needNM := (ownship.AltitudeFtMSL-float64(target))/1000*milesPerThousandFt +
		ownship.GroundspeedKts*descentLead.Hours() + decelerationNM(ownship, target-1)
	if fix, trackNM, found := m.crossingFix(ctx, input, field); found {
		plan := descentPlan{targetFt: target, fix: fix, dueInNM: trackNM - needNM}
		steepest := (ownship.AltitudeFtMSL-float64(target))/1000*steepestMilesPerThousandFt +
			ownship.GroundspeedKts*descentLead.Hours()
		if trackNM < steepest {
			// Too late to meet: the descent, without the restriction.
			plan.fix = ""
		}
		return m.steppedOverGround(ctx, state, input, plan)
	}
	return m.steppedOverGround(ctx, state, input,
		descentPlan{targetFt: target, dueInNM: distanceNM - handoffNM - needNM})
}

// crossingFix is the fix on the cleared arrival the descent is to end at: the
// first one ahead of the aircraft inside the handoff ring and not so close to
// the field that the terminal controller already has it, with the track miles
// to it along the arrival.
func (m *Module) crossingFix(ctx context.Context, input contract.Input, field contract.Airport) (string, float64, bool) {
	if m.fixes == nil {
		return "", 0, false
	}
	procedure, _, filed := m.arrival(ctx, input)
	if !filed || len(procedure.Segments) == 0 {
		return "", 0, false
	}
	ownship := input.World.Ownship
	transition := m.arrivalTransition(ctx, input, procedure)
	runways := m.arrivalRunways(ctx, input, field, procedure)
	legs := procedure.Path(runways[0], transition)
	points, _ := m.placeLegs(ctx, ownship, legs)
	latitude, longitude := ownship.LatitudeDeg, ownship.LongitudeDeg
	trackNM := 0.0
	for _, point := range points[notYetPassed(ownship, points):] {
		from := geo.At(latitude, longitude)
		trackNM += from.DistanceNM(geo.At(point.latitude, point.longitude))
		latitude, longitude = point.latitude, point.longitude
		to := geo.At(point.latitude, point.longitude)
		fromField := to.DistanceNM(field.Position())
		if fromField <= handoffNM && fromField >= crossingInsideNM {
			return point.leg.Fix, trackNM, true
		}
	}
	return "", 0, false
}

// descentTarget is the lowest level, from a floor up in thousands, that this
// position owns over the aircraft.
func (m *Module) descentTarget(ctx context.Context, input contract.Input, floorFt int) (int, bool) {
	ownship := input.World.Ownship
	for feet := floorFt; float64(feet) < ownship.AltitudeFtMSL; feet += 1000 {
		station, found := m.ownerAt(ctx, input, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(feet))
		if found && mine(station, input) {
			return feet, true
		}
	}
	return 0, false
}
