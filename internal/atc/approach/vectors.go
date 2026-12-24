package approach

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// vectorsStartNM is how close to the field an arrival flying a published
// arrival is turned toward final without having asked: inside the terminal
// area, where the downwind for a twelve-mile final begins. Until then the
// arrival is its route.
const vectorsStartNM = 25

// routeStartNM is how far out an arrival flying no published arrival is given
// its way to final: as soon as it is identified, anywhere the centre hands
// arrivals over.
//
// Into Sanya, CCA858 filed no arrival and was handed over fifty miles out
// pointed at the middle of the airport. Identified, descended and told to
// expect the ILS, it heard nothing about where to go for another twenty-five
// miles, still flying at the field — the wrong way for a downwind to 08 or
// 26, and too close to put one in by the time vectors came (A49). With no
// route to fly, the radar controller is the route from the moment it has the
// aircraft (FAA JO 7110.65 5-6-1, 5-9-1, 4-8-1): a heading, or direct to a
// fix on the approach. An arrival on a STAR keeps flying it, as before.
const routeStartNM = 60

// startVectors runs an identified arrival onto the approach it was told to
// expect, without waiting to be asked: the vector toward final and the descent
// to the altitude it is joined at, or the turn on and the clearance where the
// aircraft is already positioned for it (FAA JO 7110.65 5-9-1, 5-9-4). A pilot
// who reported the field in sight is working the visual instead, and one with
// a clearance or already on vectors has been given this.
func (m *Module) startVectors(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Approach != nil || state.Vectoring != nil || state.FieldInSight || state.HandedTo != "" {
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	startNM := float64(vectorsStartNM)
	if !m.flyingArrival(ctx, state, input, field) {
		startNM = routeStartNM
	}
	fieldPosition := field.Position()
	if fieldPosition.DistanceNM(ownship.Position()) > startNM {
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
		// Nobody asked for one: the field's, which follows the field.
		rec.Add(eventFieldRunway, runwayChosen{Runway: runway})
	}
	visual := state.Requested == nil && m.visualExpected(ctx, input, field)
	if !state.BrokenOff && onFinal(input, final) {
		return m.clearOnFinal(rec, input, final, procedure, runway, visual)
	}
	// Unasked, onto what the identification said to expect: the visual where
	// the field's arrivals expect it (A52).
	return m.vectorToFinal(ctx, rec, state, input, final, procedure, runway, nil, visual)
}

// onFinal is an arrival that needs no vector to the final it is expecting,
// because it is on it or turning onto it, with nobody too close ahead. Into
// Chicago ACA252 checked in five miles east of O'Hare on 27R's centreline and
// was turned onto heading 075, away from the runway. That heading held the
// frequency until the pilot went to Tower without the visual clearance, and
// nobody handed the aircraft over (A69). With somebody too close ahead, the
// spacing is the vectors' to make.
func onFinal(input contract.Input, f final) bool {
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
// Into Vancouver, "request vectors for the ILS runway 08R" ten miles northeast
// of the field — on the wrong side of it for a final that lies to the west —
// was answered "cleared ILS runway zero eight right approach" and, in the same
// second, "contact Tower". No heading, no altitude, and an aircraft left to
// find a final behind it on its own.
//
// An aircraft positioned to join final is turned onto it and cleared in one
// transmission (FAA JO 7110.65 5-9-4): "turn left heading zero five three,
// maintain three thousand until established on the localizer, cleared ILS
// runway zero eight right approach". One that is not is first vectored to a
// point on a downwind twelve miles out — "fly heading two six three, descend
// and maintain three thousand, vectors ILS runway zero eight right approach" —
// and the radar turns it in when it gets there.
//
// Nothing is said where the ground allows no heading and no fix is in reach
// (terrain.go): an arrival nobody asked about keeps what it has, and one that
// asked is told what to expect.
func (m *Module) vectorToFinal(ctx context.Context, rec *recorder, state State, input contract.Input, f final, procedure contract.Procedure, runway string, preface contract.Words, visual bool) (contract.Outcome, bool, error) {
	// Nobody is put onto the final, by any route, with somebody too close
	// ahead on it (final_gap.go).
	_, _, crowded := f.gapAhead(input)
	if join, joins := m.joinsFromArrival(ctx, input, f.field, runway, procedure, handedArrival(state, f.field.ICAO)); joins && !crowded {
		outcome, err := m.clearFromArrival(ctx, rec, input, f, join, runway, preface)
		return outcome, true, err
	}
	// published is the way on without a vector. One told to expect the visual
	// has the field to report instead.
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
			// In an emergency, placed to join outside the fix: turned in now
			// rather than taken round for a join two miles further out. Into
			// Miami ACA255, mayday, fourteen miles out on a base a mile and a
			// half beside the localizer, was told "turn right heading two niner
			// zero", away from the runway it had asked for (A53).
			onto = true
		}
		if _, interceptOverClear := m.interceptOver(ctx, input, f); onto && interceptOverClear {
			outcome, err := m.turnOn(ctx, rec, input, f, procedure, runway, preface)
			return outcome, true, err
		}
	}
	if instrument && !visual && !crowded && !m.flyingArrival(ctx, state, input, f.field) {
		// On no arrival: onto the approach as published, direct to a fix on it
		// (A47). One with an arrival to fly is vectored (#1444), and so is one
		// told to expect the visual.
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
		// Placed to join and too high to, or with somebody too close ahead
		// on the final: out the other way first (A18).
		heading = f.extendHeading(ownship)
	case f.pastDownwind(ownship):
		// Already further out than the downwind turns in: the downwind is
		// behind it, and flying to it is flying in toward the field. A base
		// from here, or out on its own side first where a base from here
		// is too high (A60).
		if f.extendFirst(ownship) {
			heading, extended = f.extendHeading(ownship), true
		} else {
			heading, onBase = f.baseHeading(ownship), true
		}
	}
	ground := m.overVector(ctx, state, input, f, heading)
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); !ground.asIs() && !extended && outbound < lastBaseNM {
		// The way in is into the ground: out on its own side of final first,
		// where that is clear (A91).
		out := f.extendHeading(ownship)
		if away := m.overVector(ctx, state, input, f, out); away.asIs() {
			heading, ground, onBase, extended = out, away, false, true
		}
	}
	if ground.refused {
		return published()
	}
	join := f.joinAltitude(ownship)
	needFt := max(ground.needFt, m.lowestFurtherOn(ctx, input, f, heading, onBase))
	lowest := m.raisedOver(ctx, input, join, needFt)
	oweOverGround(rec, state, join, lowest)
	descending := lowest > 0 && ownship.AltitudeFtMSL > float64(lowest+300)
	altitude, verb := 0, verbDescend
	if assigned, known := assignedLevel(state); known && (assigned <= lowest || f.measured && assigned-lowest <= leastStepFt) {
		// Already given its descent, with the identification (A43): the
		// vector does not say it again.
		descending, altitude = false, assigned
	}
	if descending {
		// As far down as is separated along the heading it is about to fly,
		// not the one it is flying now (A46).
		altitude = m.separatedDescent(ctx, rec, state, input, f, heading, join, needFt)
		descending = altitude > 0
	}
	said := m.raisedFurther(ctx, input, heading, ground.levelFt, needFt)
	if altitude == 0 && lowest > join {
		// Nobody here knows what the centre brought it down to, and the ground
		// is above where this would leave it to go.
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
	}
	if restate && altitude > 0 && !raised {
		verb = verbMaintain
	}
	speed := m.speedOffArrival(ctx, state, input, f)
	if turn := m.speedForTheTurn(ctx, input, f); turn > 0 && (speed.kts == 0 || turn < speed.kts) {
		// The downwind or base is the turn's: the speed it needs goes with it.
		speed = speedCall{kts: turn}
	}
	if state.SpeedKts > 0 && speed.kts >= state.SpeedKts {
		// Already slowed as far by this position: it stands.
		speed = speedCall{}
	}
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: altitude, HeadingDeg: f.assignedHeading(heading),
		At: input.Since(), HeadingTrueDeg: heading, SpeedKts: speed.kts,
	}
	var level contract.Words
	if altitude > 0 && (descending || raised || restate) {
		level = assignWords(verb, altitude, m.airportFor(ctx, input))
	}
	assignment.Phrase = contract.PhraseOf(vectorsWords(callsign, turnWord(ownship.HeadingDeg, heading),
		assignment.HeadingDeg, level, descending, speedWords(ownship, speed, m.standard(ctx, input)), procedure, runway, visual))
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	started := Vectoring{Runway: runway, Ident: procedure.Ident, AltitudeFt: join, Visual: visual, Base: onBase}
	if extended {
		started.Extensions = 1
	}
	rec.Add(eventVectorsStarted, vectorsStarted{Vectoring: started})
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
	// Vectors for the visual to a runway with no instrument approach are
	// flown to the runway's own centreline. Into St-Hubert on 1 December
	// POE2535 was given "turn right heading zero eight zero, vector for visual
	// approach runway two four left", which publishes none, and with no final
	// drawn nothing after it was ever said (#1292).
	final, drawn := m.finalFor(ctx, input, vectoring.Runway, procedure)
	return final, procedure, drawn
}

// The downwind and the base.
//
// Into Miami the downwind was one heading, "turn right heading two five three",
// aimed at the point twelve miles out and four beside final from where the
// aircraft was when it was said. The aircraft rolled onto it a minute and a
// half later and further on, tracked south of that point, and ended up a mile
// off the centreline instead of four with nobody correcting it (A15). And an
// aircraft at the end of a downwind still flying away was never given a base;
// the only turn this position had was the intercept, and that assumes an
// aircraft pointed at final (A14).
//
// Into Montreal on 22 November ACA4096 flew the downwind 4.8 miles beside the
// 24R final instead of 4, and was turned 075, 080, 085 in twenty seconds and
// then given the base (A57). The downwind had been kept on the bearing to the
// turn-in point, and a bearing to a point swings faster the closer it is:
// eight tenths of a mile wide is fifteen degrees at three miles and
// twenty-eight at one and a half. Each heading was judged against the one the
// aircraft was still turning from, so every readback earned another. A
// controller keeps a downwind on its line, not on a point, and says nothing
// about a few tenths of a mile in the last miles before the base, which is
// flown square to final from wherever the downwind ends.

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

// downwindTolerance is the miss let go this far from the turn-in point.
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
	// the turn ends: no reason to change it half way round (A57).
	turning := math.Abs(angleBetween(flown, ownship.HeadingDeg)) > aimAgainDeg
	if flying && (turning || miss <= downwindTolerance(gateOut-outbound)) {
		return contract.Outcome{}, false, nil
	}
	if !flying && math.Abs(angleBetween(heading, flown)) <= downwindCorrectionDeg {
		// Not on the downwind yet, and already turned toward where it goes.
		return contract.Outcome{}, false, nil
	}
	if state.Assigned != nil && state.Assigned.HeadingDeg == f.assignedHeading(heading) {
		// The heading it was given, and it is still turning to it. Into Miami
		// "turn right heading two four five" was read back, and fourteen
		// seconds later, with the aircraft halfway round, said again (A53).
		return contract.Outcome{}, false, nil
	}
	if m.waitsForGround(ctx, state, input, f, heading) {
		return contract.Outcome{}, false, nil
	}
	return m.assignHeading(ctx, rec, state, input, f, heading, vectorsAmended{})
}

// base turns an aircraft at the end of its downwind square to final, toward
// the centreline, once. The intercept follows when it is pointed at final.
//
// An arrival vectored for the visual that has not reported the field by the
// base is told with the turn to expect the instrument approach instead, a
// minute or two before it is cleared for it rather than in the same breath
// (FAA JO 7110.65 4-7-10). Into Minneapolis "vector for visual approach
// runway one seven" was followed, with nothing between, by "cleared
// localizer runway one seven approach" (A61).
func (m *Module) base(ctx context.Context, rec *recorder, state State, input contract.Input, f final, vectoring Vectoring, procedure contract.Procedure) (contract.Outcome, bool, error) {
	if vectoring.Base || m.baseWaits(ctx, state, input, f) {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); !f.roomForBase(ownship) && outbound < lastBaseNM {
		// Too close beside final to turn in from: widened first, out on its
		// own side, and the base comes once the turn has the room (A65).
		widen := f.extendHeading(ownship)
		if state.Assigned != nil && state.Assigned.HeadingDeg == f.assignedHeading(widen) ||
			m.waitsForGround(ctx, state, input, f, widen) {
			return contract.Outcome{}, false, nil
		}
		return m.assignHeading(ctx, rec, state, input, f, widen, vectorsAmended{})
	}
	heading := f.baseHeading(input.World.Ownship)
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); outbound < lastBaseNM-2 &&
		m.baseWaitsForGround(ctx, state, input, f, heading) {
		// The base is toward ground the aircraft is not above: the downwind is
		// carried on while it is clear, as far as one is for traffic (A91).
		return contract.Outcome{}, false, nil
	}
	if vectoring.Visual && !state.FieldInSight && !vectoring.InstrumentExpected && procedure.Ident != "" {
		return m.assignHeading(ctx, rec, state, input, f, heading, vectorsAmended{Base: true, Expected: true},
			expectInsteadWords(procedure, vectoring.Runway))
	}
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); outbound > lastBaseNM {
		// A downwind that ended beyond the last base, out at the end of an
		// extension, is turned back toward it: square to final from there,
		// the aircraft crosses the centreline beyond the window it is joined
		// in. Into Toronto on 1 December ROU2003 was turned "left heading
		// three two five" at the end of its extension and flew it, never
		// turned in, into Manitoba (#1292).
		heading = f.windowHeading(ownship)
	}
	return m.assignHeading(ctx, rec, state, input, f, heading, vectorsAmended{Base: true})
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
	return m.assignHeading(ctx, rec, state, input, f, heading, vectorsAmended{})
}

// assignHeading gives a heading on vectors, keeping the altitude assigned where
// the ground along it allows that, and records what it does to the vectors.
// Where the ground allows no such heading the aircraft goes onto the approach
// as published, or nothing is said (A91).
//
// A preface is said ahead of the heading and is no part of what is read back.
func (m *Module) assignHeading(ctx context.Context, rec *recorder, state State, input contract.Input, f final, trueHeading float64,
	amended vectorsAmended, preface ...contract.Words) (contract.Outcome, bool, error) {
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
		At: input.Since(), HeadingTrueDeg: trueHeading,
	}
	if state.Assigned != nil {
		assignment.AltitudeFt = state.Assigned.AltitudeFt
	}
	assignment.Phrase = contract.PhraseOf(headingWords(input.Flight.Callsign,
		turnWord(input.World.Ownship.HeadingDeg, trueHeading), assignment.HeadingDeg))
	descending := false
	join := f.joinAltitude(input.World.Ownship)
	needFt := max(ground.needFt, m.lowestFurtherOn(ctx, input, f, trueHeading, amended.Base))
	lowest := m.raisedOver(ctx, input, join, needFt)
	oweOverGround(rec, state, join, lowest)
	if raised := m.raisedFurther(ctx, input, trueHeading, ground.levelFt, needFt); raised > 0 {
		verb := m.verbTo(ctx, input, raised)
		assignment.AltitudeFt = raised
		assignment.Phrase = contract.PhraseOf(together(input.Flight.Callsign, assignment.Words(),
			assignWords(verb, raised, m.airportFor(ctx, input))))
		descending = verb == verbDescend
	} else if lowest > 0 && aboveJoin(state, input, lowest) && f.worthStepping(state, join, lowest) {
		// Held above where the approach is joined, every base is too high
		// and earns an extension, and every extension comes back to a base.
		// Into Chengdu, re-sequenced after a go-around at the missed
		// approach's 5,910 feet, AC21 was turned 005, 115, 005 and never
		// told to descend (A37). The descent goes with the heading, and an
		// extension is where the height is lost — as far down as is
		// separated along that heading (A46).
		if level := m.separatedDescent(ctx, rec, state, input, f, trueHeading, join, needFt); level > 0 &&
			float64(level) < input.World.Ownship.AltitudeFtMSL-100 {
			assignment.AltitudeFt = level
			assignment.Phrase = contract.PhraseOf(together(input.Flight.Callsign, assignment.Words(),
				assignWords(verbDescend, level, m.airportFor(ctx, input))))
			descending = true
		}
	}
	if state.Vectoring != nil {
		// Every heading on vectors asks again where the arrival ahead is,
		// which used to be asked only with the first one (A20, A55).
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
