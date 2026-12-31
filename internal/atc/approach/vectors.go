package approach

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// vectorsStartNM is how close to the field an arrival flying a published
// arrival is turned toward final without having asked: inside the terminal
// area, where the downwind for a twelve-mile final begins. Until then it flies
// the arrival.
const vectorsStartNM = 25

// routeStartNM is how far out an arrival flying no published arrival is given
// its way to final: as soon as it is identified, anywhere the centre hands
// arrivals over. With no route of its own it would fly at the field until too
// close for a downwind, so the radar controller gives it a heading, or direct
// to a fix on the approach, from the start (FAA JO 7110.65 5-6-1, 5-9-1,
// 4-8-1).
//
// One past the end of its arrival and flying away is given it from as far
// (past_arrival.go).
const routeStartNM = 60

// startVectors runs an identified arrival onto the approach it was told to
// expect, without waiting to be asked: the vector toward final and the descent
// to the altitude it is joined at, or the turn on and the clearance where the
// aircraft is already positioned for it (FAA JO 7110.65 5-9-1, 5-9-4). One with
// a clearance or already on vectors has been given this. A pilot who reported
// the field is cleared for the visual first where it can be
// (clearVisualWhenClose), and is brought round like anybody else where it
// cannot: the visual then comes with the turn onto final.
func (m *Module) startVectors(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Approach != nil || state.Vectoring != nil || state.HandedTo != "" {
		return contract.Outcome{}, false, nil
	}
	if state.FieldInSight && state.Withdrawn != nil && !m.visualHeld(ctx, input, state.Withdrawn.Runway, false) {
		// Cleared for the visual, not heard, and able to fly it still:
		// resayVisual says it again.
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	fieldPosition := field.Position()
	if fieldPosition.DistanceNM(ownship.Position()) > m.startNM(ctx, state, input, field) {
		return contract.Outcome{}, false, nil
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if !expecting || (curvedFinal(procedure) && m.visualInstead(ctx, state, input, field)) {
		return m.vectorsForVisual(ctx, rec, state, input, field)
	}
	final, drawn := m.finalFor(ctx, input, runway, procedure)
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	if state.Runway == "" {
		// Nobody asked for one, so it follows the field's runway in use.
		rec.Add(eventFieldRunway, runwayChosen{Runway: runway})
	}
	visual := state.Requested == nil && m.visualExpected(ctx, state, input, field, runway)
	if !state.BrokenOff && onFinal(m.gapFor(ctx, input, final), final) {
		if state.Emergency == nil && !visual && procedure.Ident != "" && final.tooHighOnFinal(ownship) {
			if outcome, said, err := m.vectorToFinal(ctx, rec, state, input, final, procedure, runway, nil, false); said || err != nil {
				return outcome, said, err
			}
			// No vector can be given, and it is not left with nothing.
		}
		return m.clearOnFinal(rec, input, final, procedure, runway, visual)
	}
	// Nobody asked, so use what the identification said to expect: the visual
	// where the field's arrivals expect it.
	return m.vectorToFinal(ctx, rec, state, input, final, procedure, runway, nil, visual)
}

// tooHighOnFinal reports an aircraft established on the final too high for the
// approach: above the glidepath, and to be at the altitude the final is joined
// at where the glidepath is, it would have to come down faster than a normal
// descent. One at or below that altitude is only where it is too near the
// runway to come down to it at the steepest.
func (f *final) tooHighOnFinal(ownship contract.AircraftState) bool {
	if !f.established(ownship) {
		return false
	}
	if f.pastJoining(ownship) {
		return true
	}
	if f.interceptFt <= 0 || !f.tooHigh(ownship) {
		return false
	}
	outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	miles := math.Max(outbound-f.glidepathNM(float64(f.interceptFt)), 0)
	return ownship.AltitudeFtMSL-float64(f.interceptFt) > miles*normalDescentFtPerNM
}

// onFinal is an arrival that needs no vector to the final it is expecting,
// because it is on it or turning onto it with nobody too close ahead. A vector
// would turn it away from the runway. With somebody too close ahead it is
// vectored for spacing.
func onFinal(input gapPicture, f final) bool {
	_, _, crowded := f.gapAhead(input)
	return !crowded && f.joining(input.World.Ownship)
}

// clearOnFinal is what an arrival already on its final is given instead of a
// vector. One expecting the visual is given nothing: it was told to report the
// field, and the clearance follows that report. One the radar shows
// established on the instrument approach it expects is cleared for it with no
// heading (FAA JO 7110.65 5-9-4), and one still turning in is left to finish
// the turn.
func (m *Module) clearOnFinal(rec *recorder, input contract.Input, f final, procedure contract.Procedure, runway string, visual bool) (contract.Outcome, bool, error) {
	if visual || procedure.Ident == "" || !f.established(input.World.Ownship) {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.clearEstablished(rec, input, procedure, runway, nil)
	return outcome, true, err
}

// flyingArrival is an aircraft with a published arrival into this field to
// fly: the one the centre handed it over on, or one its filed route names.
func (m *Module) flyingArrival(ctx context.Context, state State, input contract.Input, field contract.Airport) bool {
	if handed := handedArrival(state, field.ICAO); handed != "" {
		if _, published := filedArrival(field, handed); published {
			return true
		}
	}
	if m.plans == nil {
		return false
	}
	plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID)
	if err != nil || !found {
		return false
	}
	_, filed := filedArrival(field, plan.Route)
	return filed
}

// vectorToFinal answers a request for an instrument approach the way a radar
// controller does: onto the final course, at the altitude it is joined at, and
// cleared on the turn that joins it.
//
// An aircraft positioned to join final is turned onto it and cleared in one
// transmission (FAA JO 7110.65 5-9-4): "turn left heading zero five three,
// maintain three thousand until established on the localizer, cleared ILS
// runway zero eight right approach". One that is not is first vectored to a
// point on a downwind, "fly heading two six three, descend and maintain three
// thousand, vectors ILS runway zero eight right approach", and turned in when
// it gets there.
//
// Nothing is said where the ground allows no heading and no fix is in reach
// (terrain.go): an arrival nobody asked about keeps what it has, and one that
// asked is told what to expect.
func (m *Module) vectorToFinal(ctx context.Context, rec *recorder, state State, input contract.Input, f final, procedure contract.Procedure, runway string, preface contract.Words, visual bool) (contract.Outcome, bool, error) {
	// Nobody is put onto the final, by any route, with somebody too close
	// ahead on it (final_gap.go).
	_, _, crowded := f.gapAhead(m.gapFor(ctx, input, f))
	if join, joins := m.joinsFromArrival(ctx, input, f.field, runway, procedure, handedArrival(state, f.field.ICAO)); joins && !crowded &&
		!m.tooHighToJoin(ctx, state, input, f, join, runway) &&
		(state.Emergency != nil || !f.tooHighOnFinal(input.World.Ownship)) {
		outcome, err := m.clearFromArrival(ctx, rec, state, input, f, join, runway, preface)
		return outcome, true, err
	}
	// published is the way on without a vector. An arrival told to expect the
	// visual has the field to report instead.
	published := func() (contract.Outcome, bool, error) {
		if visual {
			return contract.Outcome{}, false, nil
		}
		return m.publishedInstead(ctx, rec, input, f, preface)
	}
	if f.walledIn {
		return published()
	}
	ownship := input.World.Ownship
	// With no instrument approach, the turn on is no clearance: there is
	// nothing to clear until the pilot reports the field (vectorsForVisual).
	instrument := procedure.Ident != ""
	if instrument && f.positioned(ownship) && !f.tooHigh(ownship) && !crowded {
		onto := f.joinsInTime(ownship) || !f.betterLater(ownship)
		if state.Emergency != nil && f.joinNM(ownship) >= f.latestJoinNM(ownship) {
			// In an emergency, an aircraft placed to join outside the fix is
			// turned in now rather than taken round for a join further out.
			onto = true
		}
		if _, interceptOverClear := m.interceptOver(ctx, input, f); onto && interceptOverClear {
			outcome, err := m.turnOn(ctx, rec, state, input, f, procedure, runway, preface)
			return outcome, true, err
		}
	}
	if instrument && !visual && !crowded && !m.flyingArrival(ctx, state, input, f.field) {
		// On no arrival: direct to a fix on the approach as published. One
		// with an arrival to fly is vectored, and so is one told to expect the
		// visual.
		if join, joins := m.directToFix(ctx, input, f, procedure, runway, ""); joins {
			outcome, err := m.clearDirect(ctx, rec, input, f, join, procedure, runway, preface)
			return outcome, true, err
		}
	}
	callsign := input.Flight.Callsign
	heading := f.downwindHeading(ownship)
	onBase, extended := false, false
	switch {
	case !instrument && f.positioned(ownship) && !f.tooHigh(ownship) && !crowded:
		// Placed to join the visual: toward the runway, where the field is.
		heading = f.interceptHeading(ownship)
	case f.positioned(ownship):
		// Placed to join and too high to, or with somebody too close ahead on
		// the final: out the other way first.
		heading = f.extendHeading(ownship)
	case f.pastDownwind(ownship):
		// Already further out than the downwind turns in, so flying to the
		// downwind would be flying in toward the field. Give a base from here,
		// or go out on its own side first where a base from here is too high.
		if f.extendFirst(ownship) {
			heading, extended = f.extendHeading(ownship), true
		} else {
			heading, onBase = f.baseHeading(ownship), true
		}
	}
	ground := m.overVector(ctx, state, input, f, heading)
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); !ground.asIs() && !extended && outbound < lastBaseNM {
		// The ground is in the way in: go out on its own side of final first,
		// where that is clear.
		out := f.extendHeading(ownship)
		if away := m.overVector(ctx, state, input, f, out); away.asIs() {
			heading, ground, onBase, extended = out, away, false, true
		}
	}
	if ground.refused {
		return published()
	}
	away := ""
	if instrument && input.Kind == contract.InputWorldChanged {
		// Nobody asked for it, so it can wait for a report on which it leads into nobody.
		instead, from, keep := m.firstInstead(ctx, state, input, f, heading)
		if keep {
			return contract.Outcome{}, false, nil
		}
		if away = from; away != "" {
			heading, onBase, extended = instead, false, false
			ground = m.overVector(ctx, state, input, f, heading)
		}
	}
	join := f.joinAltitude(ownship)
	needFt := max(ground.needFt, m.lowestFurtherOn(ctx, input, f, heading, onBase))
	lowest := m.raisedOver(ctx, input, join, needFt)
	oweOverGround(rec, state, join, lowest)
	descending := lowest > 0 && ownship.AltitudeFtMSL > float64(lowest+300)
	altitude, verb := 0, verbDescend
	if assigned, known := assignedLevel(state); known && (assigned <= lowest || f.measured && assigned-lowest <= leastStepFt) {
		// Already given its descent, with the identification, so the vector
		// does not say it again.
		descending, altitude = false, assigned
	}
	if descending {
		// As far down as is separated along the heading it is about to fly,
		// not the one it is flying now.
		going := withBase(state, onBase)
		altitude = m.separatedDescent(ctx, rec, going, input, f, heading, join, needFt)
		descending = altitude > 0
	}
	left, climbed := f.leftBelowJoin(state, input), false
	if level := m.levelAfterMissed(ctx, state, input.OnHeading(heading), procedure, lowest, needFt); level > 0 && !descending {
		altitude, verb, climbed = level, m.verbTo(ctx, input, level), true
		descending = verb == verbDescend
	} else if left && !m.otherIsClimbed(ctx, state, input) {
		// Left where it is, it would fly its vectors among the arrivals to a
		// parallel (climb_to_join.go).
		if level := m.separatedJoin(ctx, state, input.OnHeading(heading), lowest, needFt); level > 0 {
			altitude, verb, climbed = level, m.verbTo(ctx, input, level), true
			descending = verb == verbDescend
		}
	}
	said := m.raisedFurther(ctx, input, heading, ground.levelFt, needFt)
	if altitude == 0 && lowest > join {
		// The level it was last cleared to is unknown, and the ground is above
		// the altitude the approach is joined at, so the minimum is said.
		said = lowest
	}
	raised := altitude < said
	if raised {
		altitude, verb = said, m.verbTo(ctx, input, said)
		descending = verb == verbDescend
	}
	// The vector takes the aircraft off any arrival it was flying, and with
	// it the arrival's published speeds and levels. The level it is to keep
	// is said again, and the speed to fly instead where one is needed (FAA
	// JO 7110.65 5-6-2, 5-7-1; Doc 4444 6.5.2.4.5).
	_, _, offArrival := m.onArrival(ctx, state, input, f.field, runway)
	restate := offArrival && !descending
	if restate && altitude == 0 {
		// Nothing assigned here yet, and already down near where the
		// approach is joined: that is the level it keeps.
		altitude = lowest
		if left {
			// Below it, with traffic in the way up.
			altitude = m.levelNow(ctx, state, input)
		}
	}
	if restate && altitude > 0 && !raised && !climbed {
		verb = verbMaintain
	}
	speed := m.speedOffArrival(ctx, state, input, f)
	if turn := m.speedForTheTurn(ctx, input, f); turn > 0 && (speed.kts == 0 || turn < speed.kts) {
		// The speed the turn needs goes with the downwind or base.
		speed = speedCall{kts: turn}
	}
	if state.SpeedKts > 0 && speed.kts >= state.SpeedKts {
		// Already slowed as far by this position: it stands.
		speed = speedCall{}
	}
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: altitude, HeadingDeg: f.assignedHeading(heading),
		At: input.Since(), HeadingTrueDeg: heading, SpeedKts: speed.kts,
		Turn: turnWord(ownship.HeadingDeg, heading),
	}
	var level contract.Words
	if altitude > 0 && (descending || raised || climbed || restate) {
		level = assignWords(verb, altitude, m.airportFor(ctx, input))
	}
	assignment.LevelKept = altitude > 0 && level == nil
	assignment.Phrase = contract.PhraseOf(vectorsWords(callsign, assignment.Turn,
		assignment.HeadingDeg, level, descending, speedWords(ownship, speed, m.standard(ctx, input)), procedure, runway, visual))
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	started := Vectoring{Runway: runway, Ident: procedure.Ident, AltitudeFt: join, Visual: visual, Base: onBase}
	if extended {
		started.Extensions = 1
	}
	rec.Add(eventVectorsStarted, vectorsStarted{Vectoring: started})
	if away != "" {
		rec.Add(eventVectorsAmended, vectorsAmended{Away: away, At: input.Since()})
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction, contract.Prefaced(assignment.Words(), preface), m.assignmentElements(ctx, input, assignment, state.Assigned),
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// vectoredApproach is the approach an arrival is being vectored for, and its
// final.
func (m *Module) vectoredApproach(ctx context.Context, input contract.Input, vectoring Vectoring) (final, contract.Procedure, bool) {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return final{}, contract.Procedure{}, false
	}
	var procedure contract.Procedure
	for _, published := range field.Approaches(vectoring.Runway) {
		if published.Ident == vectoring.Ident {
			procedure = published
		}
	}
	if procedure.Ident == "" && !(vectoring.Visual && vectoring.Ident == "") {
		return final{}, contract.Procedure{}, false
	}
	// Vectors for the visual to a runway with no instrument approach are flown
	// to the runway's own centreline.
	final, drawn := m.finalFor(ctx, input, vectoring.Runway, procedure)
	return final, procedure, drawn
}

// The downwind and the base.
//
// A downwind is kept on its line beside final, not on the bearing to the
// turn-in point: that bearing swings faster the closer the point is, so
// correcting to it gives a string of small turns. A heading is judged against
// the one assigned, not the one the aircraft is still turning from, and
// nothing is said about a small miss in the last miles before the base, which
// is flown square to final from wherever the downwind ends.

const (
	// maxDownwindCorrections bounds how often one downwind is corrected.
	maxDownwindCorrections = 3
	// downwindCorrectionDeg is how far an aircraft not yet flying the
	// downwind may be headed off the way to the turn-in point before it is
	// given a new heading.
	downwindCorrectionDeg = 15
	// downwindMissNM is how far beside the downwind line the aircraft may be
	// headed to arrive at the turn-in point before it is given a new heading,
	// and downwindMissRatio how much of the distance still to go, down to
	// downwindMissLeastNM: closer in, the same miss is further off the line
	// and worth a heading sooner.
	downwindMissNM      = 1.5
	downwindMissRatio   = 0.1
	downwindMissLeastNM = 1.0
	// downwindSettledNM is how close to the turn-in point no downwind is
	// corrected any more: the base comes next.
	downwindSettledNM = 5.0
)

// downwindTolerance is the miss left uncorrected this far from the turn-in
// point.
func downwindTolerance(toGoNM float64) float64 {
	return math.Max(downwindMissLeastNM, math.Min(downwindMissNM, downwindMissRatio*toGoNM))
}

// towardGate keeps a downwind going to the point it turns in at.
func (m *Module) towardGate(ctx context.Context, rec *recorder, state State, input contract.Input, f final, vectoring Vectoring) (contract.Outcome, bool, error) {
	ownship := input.World.Ownship
	if vectoring.Corrections >= maxDownwindCorrections || awaitingReadback(state) {
		return contract.Outcome{}, false, nil
	}
	gateOut := f.gate(ownship)
	outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if gateOut-outbound <= downwindSettledNM {
		return contract.Outcome{}, false, nil
	}
	flown := flownHeading(state, input)
	heading := f.downwindHeading(ownship)
	miss, flying := f.downwindMiss(ownship, flown, gateOut)
	// Still turning to the heading it was given, which was aimed from where
	// the turn ends, so there is no reason to change it half way round.
	turning := math.Abs(angleBetween(flown, ownship.HeadingDeg)) > aimAgainDeg
	if flying && (turning || miss <= downwindTolerance(gateOut-outbound)) {
		return contract.Outcome{}, false, nil
	}
	if !flying && math.Abs(angleBetween(heading, flown)) <= downwindCorrectionDeg {
		// Not on the downwind yet, and already turned toward where it goes.
		return contract.Outcome{}, false, nil
	}
	if state.Assigned != nil && state.Assigned.HeadingDeg != 0 &&
		math.Abs(angleBetween(float64(f.assignedHeading(heading)), float64(state.Assigned.HeadingDeg))) <= 5 {
		// It has this heading already, or the next one in five-degree steps. The way
		// to the turn-in point hovers about the middle of two, and each was given in
		// turn: 045, 040, 045.
		return contract.Outcome{}, false, nil
	}
	if m.waitsForGround(ctx, state, input, f, heading) {
		return contract.Outcome{}, false, nil
	}
	outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, heading, vectorsAmended{})
	return outcome, said, err
}

// base turns an aircraft at the end of its downwind square to final, toward
// the centreline, once. The intercept follows when it is pointed at final.
//
// An arrival vectored for the visual that has not reported the field by the
// base is told with the turn to expect the instrument approach instead, so it
// hears of the change well before the clearance (FAA JO 7110.65 4-7-10).
func (m *Module) base(ctx context.Context, rec *recorder, state State, input contract.Input, f final, vectoring Vectoring, procedure contract.Procedure) (contract.Outcome, bool, error) {
	if vectoring.Base || m.baseWaits(ctx, state, input, f) {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); !f.roomForBase(ownship) && outbound < widenedNM {
		// Too close beside final to turn in from: widened first, out on its
		// own side, and the base comes once the turn has the room. Past the last base
		// too: given there without the room, the base goes through the final.
		widen := f.extendHeading(ownship)
		if state.Assigned != nil && state.Assigned.HeadingDeg == f.assignedHeading(widen) ||
			m.waitsForGround(ctx, state, input, f, widen) {
			return contract.Outcome{}, false, nil
		}
		outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, widen, vectorsAmended{})
		return outcome, said, err
	}
	heading := f.baseHeading(input.World.Ownship)
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); outbound < lastBaseNM-2 &&
		m.baseWaitsForGround(ctx, state, input, f, heading) {
		// The base is toward ground the aircraft is not above: the downwind is
		// carried on while it is clear, as far as one is for traffic.
		return contract.Outcome{}, false, nil
	}
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); outbound > lastBaseNM {
		// A downwind that ended beyond the last base, at the end of an
		// extension, is turned back toward it. A base square to final from
		// there would cross the centreline beyond the window it can be joined
		// in.
		heading = f.windowHeading(ownship)
	}
	if vectoring.Visual && !state.FieldInSight && !vectoring.InstrumentExpected && procedure.Ident != "" {
		outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, heading, vectorsAmended{Base: true, Expected: true},
			expectInsteadWords(procedure, vectoring.Runway))
		return outcome, said, err
	}
	outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, heading, vectorsAmended{Base: true})
	return outcome, said, err
}

// windowCorrectionDeg is how far off the way back into the window an aircraft
// beyond it may be flying before it is given the heading again.
const windowCorrectionDeg = 20

// towardWindow turns an aircraft on a base beyond the window back toward it,
// once, and again only if it is flying well off that way.
func (m *Module) towardWindow(ctx context.Context, rec *recorder, state State, input contract.Input, f final) (contract.Outcome, bool, error) {
	if awaitingReadback(state) {
		return contract.Outcome{}, false, nil
	}
	heading := f.windowHeading(input.World.Ownship)
	if math.Abs(angleBetween(heading, flownHeading(state, input))) <= windowCorrectionDeg {
		return contract.Outcome{}, false, nil
	}
	if m.waitsForGround(ctx, state, input, f, heading) {
		return contract.Outcome{}, false, nil
	}
	outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, heading, vectorsAmended{})
	return outcome, said, err
}

// assignHeading gives a heading on vectors, keeping the altitude assigned
// where the ground along it allows that, and records what it does to the
// vectors. Where the ground allows no such heading the aircraft goes onto the
// approach as published, or nothing is said.
//
// A preface is said ahead of the heading and is no part of what is read back.
func (m *Module) assignHeading(ctx context.Context, rec *recorder, state State, input contract.Input, f final, trueHeading float64,
	amended vectorsAmended, preface ...contract.Words) (contract.Outcome, bool, error) {
	return m.assignHeadingClimbing(ctx, rec, state, input, f, trueHeading, 0, amended, preface...)
}

// assignHeadingClimbing is assignHeading with a level to climb to for traffic along the
// heading (climbAlong), zero for none. The level it leaves is owed to it.
func (m *Module) assignHeadingClimbing(ctx context.Context, rec *recorder, state State, input contract.Input, f final, trueHeading float64,
	climbTo int, amended vectorsAmended, preface ...contract.Words) (contract.Outcome, bool, error) {
	ground := m.overVector(ctx, state, input, f, trueHeading)
	if ground.refused {
		if state.Vectoring == nil || state.FieldInSight {
			// With the field in sight the visual is what comes next.
			return contract.Outcome{}, false, nil
		}
		return m.publishedInstead(ctx, rec, input, f, m.expectInsteadPreface(state, *state.Vectoring, f.procedure))
	}
	rec.Add(eventVectorsAmended, amended)
	assignment := Assignment{
		ID: input.TransmissionID(), HeadingDeg: f.assignedHeading(trueHeading),
		At: input.Since(), HeadingTrueDeg: trueHeading, Turn: turnWord(input.World.Ownship.HeadingDeg, trueHeading),
	}
	if state.Assigned != nil {
		assignment.AltitudeFt, assignment.LevelKept = state.Assigned.AltitudeFt, true
	}
	assignment.Phrase = contract.PhraseOf(headingWords(input.Flight.Callsign, assignment.Turn, assignment.HeadingDeg))
	descending := false
	join := f.joinAltitude(input.World.Ownship)
	needFt := max(ground.needFt, m.lowestFurtherOn(ctx, input, f, trueHeading, amended.Base))
	lowest := m.raisedOver(ctx, input, join, needFt)
	oweOverGround(rec, state, join, lowest)
	raised := m.raisedFurther(ctx, input, trueHeading, ground.levelFt, needFt)
	if climbTo > raised {
		raised = climbTo
		oweReplacedLevel(rec, state, m.levelAfterClimb(ctx, state, input, climbTo), climbTo)
	}
	if raised > 0 {
		verb := m.verbTo(ctx, input, raised)
		assignment.AltitudeFt, assignment.LevelKept = raised, false
		assignment.Phrase = contract.PhraseOf(together(input.Flight.Callsign, assignment.Words(),
			assignWords(verb, raised, m.airportFor(ctx, input))))
		descending = verb == verbDescend
	} else if lowest > 0 && aboveJoin(state, input, lowest) && f.worthStepping(state, join, lowest) {
		// Held above where the approach is joined, every base is too high and
		// earns an extension, and every extension comes back to a base. So the
		// descent goes with the heading, as far down as is separated along it.
		going := withBase(state, amended.stillOnBase(state))
		if level := m.separatedDescent(ctx, rec, going, input, f, trueHeading, join, needFt); level > 0 &&
			float64(level) < input.World.Ownship.AltitudeFtMSL-100 {
			assignment.AltitudeFt, assignment.LevelKept = level, false
			assignment.Phrase = contract.PhraseOf(together(input.Flight.Callsign, assignment.Words(),
				assignWords(verbDescend, level, m.airportFor(ctx, input))))
			descending = true
		}
	}
	if state.Vectoring != nil {
		// The sequence may have changed, so every heading on vectors checks
		// the arrival ahead again.
		speed := m.sequenceSpeed(ctx, input, f)
		if turn := m.speedForTheTurn(ctx, input, f); turn > 0 && (speed == 0 || turn < speed) {
			// Slowed for the turn onto final with the heading that takes it
			// there, the base included, rather than after it is flown.
			speed = turn
		}
		if speed > 0 && (state.SpeedKts == 0 || speed < state.SpeedKts) {
			assignment.SpeedKts = speed
			// A turbojet is told which comes first when it is to descend and
			// slow (FAA JO 7110.65 5-7-2).
			said := speedWords(input.World.Ownship, speedCall{kts: speed}, m.standard(ctx, input))
			if descending {
				said = line("then", "instruction", said)
			}
			assignment.Phrase = contract.PhraseOf(together(input.Flight.Callsign, assignment.Words(), said))
		}
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	words := assignment.Words()
	for _, said := range preface {
		words = contract.Prefaced(words, said)
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction, words, m.assignmentElements(ctx, input, assignment, state.Assigned),
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}
