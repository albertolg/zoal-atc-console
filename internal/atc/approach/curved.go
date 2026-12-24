package approach

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An approach that turns all the way down.
//
// Into Queenstown on 15 December ANZ115 was on the UBDA6B, whose runway 23
// branch ends at UGPED, where a transition of both RNAV approaches to 23
// begins. Both are flown on radius-to-fix legs between the mountains to half a
// mile from the threshold, and neither has a straight final. This position
// passed over the connection, because an approach with those legs is one it
// does not run an arrival onto unasked, drew a final down the one straight leg
// it found, 44 degrees off the runway, and vectored the aircraft to it as it
// would at a flat field (A89).
//
// An approach whose final turns has no final approach course to vector to. It
// is joined where it is published to begin (FAA JO 7110.65 4-8-1):
//   - from an arrival that ends at one of its initial approach fixes, cleared at
//     least three miles before that fix and naming it: "at UGPED, cleared RNAV
//     Zulu runway two three approach";
//   - otherwise direct to an initial approach fix at ninety degrees or less
//     (direct.go), or on a heading to where that can be given.
//
// Everything here asks curvedFinal of the one procedure being flown, so an
// approach with a straight final is vectored to as it always was.

const (
	// connectionLeastNM is how far before the connection fix the approach is
	// cleared, at least (4-8-1).
	connectionLeastNM = 3.0
	// onPublishedNM is how far from the published path an aircraft can be and
	// still be flying it. The turns are drawn here as the straight lines between
	// their ends, up to half a mile inside the arc.
	onPublishedNM = 2.0
	// closeInNM is how near the runway an aircraft cleared for the approach is
	// Tower's, on the published path or not.
	closeInNM = 5.0
	// outsideFixNM is how far out on the reverse of the course leaving a starting
	// fix an arrival is headed, to be cleared direct to it from there, and
	// outsideReachedNM is near enough to that point to be there.
	outsideFixNM     = 10.0
	outsideReachedNM = 3.0
	// towardFixOffDeg is how far off the way there an arrival may be flying
	// before it is given the heading again.
	towardFixOffDeg = 20.0
)

// curvedFinal is an approach whose final segment has a radius-to-fix leg before
// the runway.
func curvedFinal(procedure contract.Procedure) bool {
	for _, segment := range procedure.Segments {
		if segment.Kind != contract.SegmentFinal {
			continue
		}
		for _, leg := range segment.Legs {
			if leg.Missed {
				break
			}
			if leg.Path == "RF" {
				return true
			}
			if strings.HasPrefix(leg.Fix, "RW") {
				break
			}
		}
	}
	return false
}

// curvedOnly is a runway every published approach to which has a curved final.
func curvedOnly(published []contract.Procedure) bool {
	return len(published) > 0 && !slices.ContainsFunc(published, func(p contract.Procedure) bool { return !curvedFinal(p) })
}

// publishedApproach is the runway's own centreline and field, for an approach
// that has no final of its own to draw: where its altitudes and its threshold
// are measured from, and never what an arrival is vectored to.
func (m *Module) publishedApproach(ctx context.Context, input contract.Input, runway string, procedure contract.Procedure) (final, bool) {
	f, drawn := m.finalFor(ctx, input, runway, contract.Procedure{})
	f.procedure = procedure
	// Nobody joins the centreline, so the ground out along it is no floor.
	f.joinGroundFt, f.walledIn = 0, false
	_, f.interceptFt = publishedFinal(procedure)
	return f, drawn
}

// highestFloor is the highest sector altitude the field publishes. An arrival
// on its way to a starting fix crosses sectors this position does not follow it
// through one by one: into Queenstown 9,800 feet was given in one, with 11,400
// published in the next.
func (f *final) highestFloor() int {
	highest := 0
	for _, safe := range f.field.SafeAltitudes {
		for _, sector := range safe.Sectors {
			highest = max(highest, sector.AltitudeFt)
		}
	}
	return roundUpHundred(highest)
}

// startsAtFt is what an arrival is brought down to before the approach: never
// below the highest sector, nor below what the approach publishes where it
// begins.
func (f *final) startsAtFt(fixFt int) int {
	return max(f.highestFloor(), roundUpHundred(fixFt), roundUpHundred(f.interceptFt))
}

// connection is an arrival the aircraft is flying that ends where the approach
// begins.
type connection struct {
	arrival contract.Procedure
	fix     string
	fixFt   int
	// restricted is the last fix still ahead that the arrival publishes an
	// altitude at; empty where there is none.
	restricted string
	// path is what is left to fly, from the aircraft to the threshold.
	path publishedPath
}

// connectsFrom is the arrival this aircraft is flying, where it ends at a
// transition of the approach at least connectionLeastNM ahead.
func (m *Module) connectsFrom(ctx context.Context, state State, input contract.Input, f final, procedure contract.Procedure) (connection, bool) {
	if m.fixes == nil {
		return connection{}, false
	}
	arrival, filed := m.arrivalFor(ctx, input, f.field, handedArrival(state, f.field.ICAO))
	if !filed {
		return connection{}, false
	}
	ownship := input.World.Ownship
	// The common route and the runway's branch alone first, and then with each
	// way onto it: forty-nine miles out ANZ115 was between DOVOT and UBDAM, on
	// the arrival and not yet on the branch.
	for _, entry := range append([]string{""}, arrival.Transitions...) {
		points, nearest, flying := m.alongArrival(ctx, ownship, f.field, arrival.Path(f.runway, entry))
		if !flying {
			continue
		}
		end := points[len(points)-1].leg.Fix
		if !slices.ContainsFunc(procedure.Transitions, func(t string) bool { return strings.EqualFold(t, end) }) {
			continue
		}
		path := publishedPath{ownship.Position()}
		for _, point := range points[nearest+1:] {
			path = append(path, geo.At(point.latitude, point.longitude))
		}
		from := geo.At(points[nearest].latitude, points[nearest].longitude)
		if math.Abs(angleBetween(flownTrack(ownship), from.BearingTo(path[1]))) > 90 || path.miles() < connectionLeastNM {
			continue
		}
		rest, placed := m.approachPath(ctx, f, procedure, end)
		if !placed {
			continue
		}
		join := connection{arrival: arrival, fix: end, path: append(path, rest...)}
		if legs := procedure.Path(f.runway, end); len(legs) > 0 {
			join.fixFt = legs[0].AltitudeFt
		}
		for _, point := range points[nearest+1:] {
			if point.leg.AltitudeFt > 0 {
				join.restricted = point.leg.Fix
			}
		}
		return join, true
	}
	return connection{}, false
}

// expectedConnection is connectsFrom for the approach an arrival is told to
// expect, where its final curves.
func (m *Module) expectedConnection(ctx context.Context, state State, input contract.Input) (connection, bool) {
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if !expecting || !curvedFinal(procedure) {
		return connection{}, false
	}
	f, drawn := m.publishedApproach(ctx, input, runway, procedure)
	if !drawn {
		return connection{}, false
	}
	return m.connectsFrom(ctx, state, input, f, procedure)
}

func flownTrack(ownship contract.AircraftState) float64 {
	if ownship.GroundTrackKnown {
		return ownship.GroundTrackDeg
	}
	return ownship.HeadingDeg
}

// publishedPath is a published path over the ground, in the order it is flown.
type publishedPath []geo.Point

func (p publishedPath) miles() float64 {
	total := 0.0
	for i := 1; i < len(p); i++ {
		total += p[i-1].DistanceNM(p[i])
	}
	return total
}

// toGo is how far an aircraft has left to fly on the path, where it is on it
// and flying it forward.
func (p publishedPath) toGo(at geo.Point, trackDeg float64) (float64, bool) {
	best, bestOff := 0.0, math.Inf(1)
	for i := 1; i < len(p); i++ {
		off := segmentNM(at.LatitudeDeg, at.LongitudeDeg, p[i-1].LatitudeDeg, p[i-1].LongitudeDeg, p[i].LatitudeDeg, p[i].LongitudeDeg)
		if off > onPublishedNM || off >= bestOff || math.Abs(angleBetween(trackDeg, p[i-1].BearingTo(p[i]))) > 90 {
			continue
		}
		best, bestOff = at.DistanceNM(p[i])+p[i:].miles(), off
	}
	return best, !math.IsInf(bestOff, 1)
}

// crowded reports an arrival ahead on the path closer than two are put on one
// final (finalGapNM).
func (p publishedPath) crowded(input contract.Input) bool {
	own := p.miles()
	return slices.ContainsFunc(input.World.Tracks, func(track contract.Track) bool {
		if track.OnGround || track.AltitudeFtMSL > input.World.Ownship.AltitudeFtMSL+joiningFt {
			return false
		}
		left, flying := p.toGo(track.Position(), track.GroundTrackDeg)
		return flying && left <= own && own-left < finalGapNM
	})
}

// approachPath is the approach from one of its transitions to the threshold.
func (m *Module) approachPath(ctx context.Context, f final, procedure contract.Procedure, transition string) (publishedPath, bool) {
	points, placed := m.place(ctx, f, procedure.Path(f.runway, transition))
	if !placed || len(points) == 0 {
		return nil, false
	}
	path := make(publishedPath, 0, len(points)+1)
	for _, point := range points {
		path = append(path, geo.At(point[0], point[1]))
	}
	return append(path, geo.At(f.thresholdLat, f.thresholdLon)), true
}

// onCurvedApproach is how far an aircraft cleared for an approach with a curved
// final has left to fly on it, and whether it is on it. Not curved where it is
// cleared for anything else, or the approach cannot be placed.
//
// On it, too, close in to the runway whatever the path there was: an aircraft
// that cut a corner of it is otherwise never sent to Tower.
func (m *Module) onCurvedApproach(ctx context.Context, state State, input contract.Input) (miles float64, on, curved bool) {
	if state.Approach == nil || !state.Approach.Curved {
		return 0, false, false
	}
	procedure, found := m.vectoredProcedure(ctx, input, Vectoring{Runway: state.Approach.Runway, Ident: state.Approach.Ident})
	if !found {
		return 0, false, false
	}
	miles, on, curved = m.onApproachPath(ctx, input, state.Approach.Runway, procedure)
	if f, drawn := m.publishedApproach(ctx, input, state.Approach.Runway, procedure); drawn && !on {
		point := geo.At(f.thresholdLat, f.thresholdLon)
		near := point.DistanceNM(input.World.Ownship.Position())
		if near <= closeInNM {
			return near, true, true
		}
	}
	return miles, on, curved
}

func (m *Module) onApproachPath(ctx context.Context, input contract.Input, runway string, procedure contract.Procedure) (miles float64, on, placed bool) {
	f, drawn := m.publishedApproach(ctx, input, runway, procedure)
	if !drawn || m.fixes == nil {
		return 0, false, false
	}
	ownship := input.World.Ownship
	for _, transition := range append([]string{""}, procedure.Transitions...) {
		path, known := m.approachPath(ctx, f, procedure, transition)
		if !known {
			continue
		}
		placed = true
		if left, flying := path.toGo(ownship.Position(), flownTrack(ownship)); flying {
			return left, true, true
		}
	}
	return 0, false, placed
}

// towardPublished takes an arrival expecting an approach with a curved final
// onto it, without waiting to be asked: the clearance from its arrival inside
// the terminal area, and otherwise its way to a starting fix as soon as it is
// identified (vectorsStartNM, routeStartNM).
func (m *Module) towardPublished(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Approach != nil || state.HandedTo != "" || state.FieldInSight || state.MissedPending || awaitingReadback(state) {
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if vectoring := state.Vectoring; vectoring != nil && vectoring.Ident != "" {
		procedure, expecting = m.vectoredProcedure(ctx, input, *vectoring)
		runway = vectoring.Runway
	}
	if !expecting || !curvedFinal(procedure) || m.visualInstead(ctx, state, input, field) {
		return contract.Outcome{}, false, nil
	}
	startNM := float64(routeStartNM)
	if m.flyingArrival(ctx, state, input, field) {
		startNM = vectorsStartNM
	}
	fieldPosition := field.Position()
	if state.Vectoring == nil && fieldPosition.DistanceNM(input.World.Ownship.Position()) > startNM {
		return contract.Outcome{}, false, nil
	}
	f, drawn := m.publishedApproach(ctx, input, runway, procedure)
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	if state.Runway == "" {
		rec.Add(eventFieldRunway, runwayChosen{Runway: runway})
	}
	return m.ontoPublished(ctx, rec, state, input, f, procedure, nil)
}

// visualInstead is an arrival being worked for the visual at a runway whose
// approaches all curve: told to expect it, or already on vectors for it, in
// weather it can be flown in. Those vectors are to the runway's own centreline
// (vectorsForVisual).
func (m *Module) visualInstead(ctx context.Context, state State, input contract.Input, field contract.Airport) bool {
	if state.Vectoring != nil && state.Vectoring.Ident == "" {
		return m.reportedVisual(ctx, input)
	}
	return state.Vectoring == nil && state.Requested == nil && m.visualExpected(ctx, input, field)
}

// ontoPublished is the next thing that puts this aircraft on the approach, or
// nothing where what it is doing already does.
func (m *Module) ontoPublished(ctx context.Context, rec *recorder, state State, input contract.Input, f final,
	procedure contract.Procedure, preface contract.Words) (contract.Outcome, bool, error) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() || m.stillOnMissed(state, input, f) {
		return contract.Outcome{}, false, nil
	}
	if join, joins := m.connectsFrom(ctx, state, input, f, procedure); joins {
		if join.path.crowded(input) {
			// It flies its arrival meanwhile, and is cleared when the gap is
			// there.
			return contract.Outcome{}, false, nil
		}
		level, owed := connectionLevel(state, input, f, join)
		if owed {
			if _, separated := m.clearLevel(ctx, input, level); !separated {
				return contract.Outcome{}, false, nil
			}
		}
		outcome, err := m.clearFromConnection(ctx, rec, input, f, join, procedure, level, owed, preface)
		return outcome, true, err
	}
	if join, joins := m.directToFix(ctx, input, f, procedure, f.runway, ""); joins && !m.crowdedFrom(ctx, input, f, procedure, join.fix) {
		outcome, err := m.clearDirect(ctx, rec, input, f, join, procedure, f.runway, preface)
		return outcome, true, err
	}
	return m.towardStart(ctx, rec, state, input, f, procedure, preface)
}

func (m *Module) crowdedFrom(ctx context.Context, input contract.Input, f final, procedure contract.Procedure, fix string) bool {
	rest, placed := m.approachPath(ctx, f, procedure, fix)
	return placed && append(publishedPath{input.World.Ownship.Position()}, rest...).crowded(input)
}

// connectionLevel is what an arrival is brought down to before the fix it joins
// at, and whether it has still to be told: a descent already given is not given
// again, and it is never a climb.
func connectionLevel(state State, input contract.Input, f final, join connection) (level int, owed bool) {
	level = f.startsAtFt(join.fixFt)
	assigned, known := assignedLevel(state)
	return level, input.World.Ownship.AltitudeFtMSL > float64(level+maintainWithinFt) && (!known || assigned > level)
}

// clearFromConnection clears the approach from the arrival, naming the fix they
// meet at (4-8-1). The arrival's own altitudes are kept where it publishes any,
// because between mountains they are what makes it safe: "descend via STAR to
// one one thousand four hundred feet, at UGPED, cleared RNAV Zulu runway two
// three approach".
func (m *Module) clearFromConnection(ctx context.Context, rec *recorder, input contract.Input, f final,
	join connection, procedure contract.Procedure, level int, owed bool, preface contract.Words) (contract.Outcome, error) {
	at := []contract.Words{line("at_fix", "fix", spokenFix(join.fix))}
	switch {
	case owed && join.restricted != "":
		at = append([]contract.Words{viaArrivalWords(join, level, f.field)}, at...)
	case owed:
		at = []contract.Words{line("until_fix", "instruction", assignWords(verbMaintain, level, f.field), "fix", spokenFix(join.fix))}
	}
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: string(procedure.Approach),
		Ident: procedure.Ident, Runway: f.runway, Curved: true, From: join.fix, At: input.Since(),

		Phrase: contract.PhraseOf(address(input.Flight.Callsign, then(joined(", ",
			append(at, line("cleared_approach", "approach", approachRunway(approachName(procedure), f.runway)))...), ".")))}
	elements := clearance.elements()
	if owed {
		elements = append([]contract.Element{m.levelElement(ctx, input, level)}, elements...)
	}
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, contract.Prefaced(clearance.Words(), preface), elements,
		readbacks.Arm(clearance.ID, input.Since()))
}

// viaArrivalWords is a descent on the arrival that keeps every altitude it
// publishes and then holds at a level: "except after LADIP maintain" under FAA
// JO 7110.65 4-5-7, and Doc 4444 6.5.2.4 gives the level to descend to.
func viaArrivalWords(join connection, level int, field contract.Airport) contract.Words {
	if field.Standard() == contract.StandardFAA {
		return line("descend_via_arrival", "procedure", join.arrival.Ident,
			"fix", spokenFix(join.restricted), "level", levelPhrase(level, field))
	}
	return line("descend_via_star", "level", levelPhrase(level, field))
}

// startingFix is a fix 4-8-1 lets an approach be started at from a vector: where
// it is, and the point outside it an arrival is headed to.
type startingFix struct {
	fix         string
	outside     geo.Point
	outboundDeg float64
}

func (m *Module) startingFixes(ctx context.Context, f final, procedure contract.Procedure) []startingFix {
	if m.fixes == nil {
		return nil
	}
	role := startingRole(procedure, f.runway)
	var starts []startingFix
	for _, transition := range append([]string{""}, procedure.Transitions...) {
		legs := procedure.Path(f.runway, transition)
		points, placed := m.place(ctx, f, legs)
		if !placed {
			continue
		}
		for i, leg := range legs {
			if leg.Role != role || leg.Fix == "" || i+1 >= len(legs) || leg.Path == "RF" || legs[i+1].Path == "RF" {
				continue
			}
			leaving, published := courseLeaving(f, legs, points, i)
			if !published {
				continue
			}
			outbound := math.Mod(leaving+180, 360)
			point := geo.At(points[i][0], points[i][1])
			starts = append(starts, startingFix{fix: leg.Fix, outboundDeg: outbound,
				outside: point.Ahead(outbound, outsideFixNM, time.Hour)})
		}
	}
	return starts
}

// towardStart heads an arrival for a point outside a starting fix, from where
// it can be cleared direct to it: "turn left heading one nine zero, maintain
// one one thousand four hundred, vectors RNAV Zulu runway two three approach".
// It is held at the highest sector altitude on the way, and above the ground
// there, because it is off every published route. Where the ground does not
// allow the heading to the nearest of them the next is tried (A91). One that
// gets there and still cannot be cleared, too high or held by traffic, is taken
// out past the point and back.
func (m *Module) towardStart(ctx context.Context, rec *recorder, state State, input contract.Input, f final,
	procedure contract.Procedure, preface contract.Words) (contract.Outcome, bool, error) {
	starts := m.startingFixes(ctx, f, procedure)
	if len(starts) == 0 {
		// Every way onto it begins with a turn, which nobody is vectored or
		// cleared direct to, and no arrival leads there.
		outcome, err := m.offerInstead(ctx, rec, state, input, f.field, f.runway, "no_way_onto_it")
		return outcome, true, err
	}
	ownship := input.World.Ownship
	toward := ""
	if state.Vectoring != nil {
		toward = state.Vectoring.Toward
	}
	slices.SortStableFunc(starts, func(a, b startingFix) int {
		if headed := a.fix == toward; toward != "" && headed != (b.fix == toward) {
			if headed {
				return -1
			}
			return 1
		}
		ownshipPosition := ownship.Position()
		return int(ownshipPosition.DistanceNM(a.outside)*100) - int(ownshipPosition.DistanceNM(b.outside)*100)
	})
	var start startingFix
	var heading float64
	var ground overGround
	for _, start = range starts {
		heading = start.outboundDeg
		along := unplanned(ownship.Vectored(heading))
		ownshipPosition := ownship.Position()
		if ownshipPosition.DistanceNM(start.outside) > outsideReachedNM {
			heading = ownshipPosition.BearingTo(start.outside)
			along = wayTo(ownship, start.outside)
		}
		if state.Vectoring != nil && state.Vectoring.Ident == procedure.Ident &&
			math.Abs(angleBetween(heading, flownHeading(state, input))) <= towardFixOffDeg {
			return contract.Outcome{}, false, nil
		}
		if ground = m.over(ctx, input, along, heading, m.goingTo(ctx, state, input)); !ground.refused {
			break
		}
	}
	if ground.refused {
		return contract.Outcome{}, false, nil
	}
	floor := f.startsAtFt(0)
	lowest := m.raisedOver(ctx, input, floor, ground.needFt)
	oweOverGround(rec, state, floor, lowest)
	assigned, known := assignedLevel(state)
	altitude, verb := 0, verbMaintain
	if known {
		altitude = assigned
	}
	at := ownship.AltitudeFtMSL
	if lowest > floor {
		// Read the way a level raised for the ground is said.
		at = ownship.ReadoutFt(f.field.FlightLevel(float64(lowest)))
	}
	switch {
	case at < float64(lowest-100):
		altitude, verb = lowest, verbClimb
	case at > float64(lowest+maintainWithinFt) && (!known || assigned > lowest):
		if level := m.separatedDescent(ctx, rec, state, input, f, heading, floor, ground.needFt); level > 0 {
			altitude, verb = level, verbDescend
		}
	case !known:
		altitude = lowest
	}
	if altitude < ground.levelFt {
		altitude, verb = ground.levelFt, m.verbTo(ctx, input, ground.levelFt)
	}
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: altitude, HeadingDeg: f.assignedHeading(heading),
		At: input.Since(), HeadingTrueDeg: heading,
	}
	parts := []contract.Words{headingClause(turnWord(ownship.HeadingDeg, heading), assignment.HeadingDeg)}
	if altitude > 0 {
		parts = append(parts, assignWords(verb, altitude, f.field))
	}
	parts = append(parts, line("vectors_approach", "approach", approachRunway(approachName(procedure), f.runway)))
	assignment.Phrase = contract.PhraseOf(address(input.Flight.Callsign, then(joined(", ", parts...), ".")))
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	rec.Add(eventVectorsStarted, vectorsStarted{Vectoring: Vectoring{
		Runway: f.runway, Ident: procedure.Ident, AltitudeFt: floor, Toward: start.fix,
	}})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, contract.Prefaced(assignment.Words(), preface),
		m.assignmentElements(ctx, input, assignment, state.Assigned), readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// stillOnMissed is an aircraft on the published missed approach, or climbing
// out of a visual, that has not reached the highest sector altitude. Off the
// published track below it there is nothing to say the ground is clear, so it
// is left there until it has.
func (m *Module) stillOnMissed(state State, input contract.Input, f final) bool {
	return state.OnMissed && input.World.Ownship.AltitudeFtMSL < float64(f.highestFloor()-100)
}

// askedForPublished answers a pilot asking for an approach with a curved final:
// onto it now where it can be given, and otherwise that they can expect it.
func (m *Module) askedForPublished(ctx context.Context, rec *recorder, state State, input contract.Input,
	procedure contract.Procedure, runway string, established bool, preface contract.Words) (contract.Outcome, error) {
	if established {
		if _, on, _ := m.onApproachPath(ctx, input, runway, procedure); on {
			return m.clearEstablished(rec, input, procedure, runway, preface)
		}
	}
	f, drawn := m.publishedApproach(ctx, input, runway, procedure)
	if !drawn {
		return m.clearEstablished(rec, input, procedure, runway, preface)
	}
	if outcome, said, err := m.ontoPublished(ctx, rec, state, input, f, procedure, preface); said || err != nil {
		return outcome, err
	}
	return rec.speak(input, contract.CategoryAdvisory,
		contract.Prefaced(expectApproachWords(input.Flight.Callsign, procedure, runway), preface))
}

// offerInstead is what else there is for a pilot who cannot fly an approach
// that needs special authorisation (AIM 5-4-18), or one nothing published leads
// onto from here: another approach to the runway, the visual in weather for it,
// another runway's approach, or the question what they intend.
func (m *Module) offerInstead(ctx context.Context, rec *recorder, state State, input contract.Input, field contract.Airport,
	runway, reason string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	timers := cancelOutstanding(state)
	rec.Add(eventAuthorisationLacking, authorisationLacking{Runway: runway, Reason: reason})
	for _, procedure := range field.Approaches(runway) {
		if !authorisationRequired(procedure) {
			chosen, _ := pick(field.Approaches(runway), "")
			// Straight in from here as anywhere else (startVectors).
			return rec.speak(input, contract.CategoryAdvisory, expectApproachWords(callsign, chosen, runway), timers...)
		}
	}
	if m.reportedVisual(ctx, input) {
		return rec.speak(input, contract.CategoryAdvisory,
			joined(" ", expectVisualWords(callsign, runway), reportFieldWords("", fieldName(field))), timers...)
	}
	for _, procedure := range field.Procedures {
		if procedure.Kind == contract.ProcedureApproach && len(procedure.Runways) > 0 && !authorisationRequired(procedure) {
			return rec.speak(input, contract.CategoryAdvisory, address(callsign, then(joined(", ",
				line("unable_runway", "runway", spokenRunway(runway)),
				line("approach_available", "approach", approachRunway(approachName(procedure), procedure.Runways[0]))), ".")), timers...)
		}
	}
	return rec.speak(input, contract.CategoryAdvisory,
		address(callsign, line("no_other_approach", "runway", spokenRunway(runway))), timers...)
}

// publishedMissed answers a missed approach off an approach with a curved
// final. The clearance for it was also one for its published missed approach
// (4-8-9), which is the way out between the mountains; the vector that answers
// a missed approach elsewhere is a turn off it at the bottom. A visual approach
// publishes none, so that aircraft is climbed. Neither is given a heading until
// it is above the highest sector (stillOnMissed).
//
// Elsewhere it is the answer to a missed approach whose vector the ground does
// not allow (A91).
func (m *Module) publishedMissed(ctx context.Context, rec *recorder, state State, input contract.Input,
	procedure contract.Procedure, runway string, timers []contract.TimerChange) (contract.Outcome, error) {
	f, _ := m.publishedApproach(ctx, input, runway, procedure)
	altitude := max(missedAltitude(procedure), f.highestFloor())
	ownship := input.World.Ownship
	parts := []contract.Words{line("roger_clause")}
	if state.OnMissed || (state.Approach != nil && state.Approach.Ident != "") {
		parts = append(parts, line("fly_published_missed"))
	} else {
		altitude = m.raisedOver(ctx, input, altitude, m.lowestOver(ctx, input, onTrack(ownship).For(contract.UnplannedVector)))
	}
	if altitude <= 0 {
		parts = append(parts, line("expect_approach", "approach", approachRunway(approachName(procedure), runway)))
		return rec.speak(input, contract.CategoryAdvisory, address(input.Flight.Callsign, then(joined(", ", parts...), ".")), timers...)
	}
	verb := verbMaintain
	if float64(altitude) > ownship.AltitudeFtMSL+100 {
		verb = verbClimb
	}
	parts = append(parts, assignWords(verb, altitude, m.airportFor(ctx, input)),
		line("expect_approach", "approach", approachRunway(approachName(procedure), runway)))
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: altitude, At: input.Since(),
		Phrase: contract.PhraseOf(address(input.Flight.Callsign, then(joined(", ", parts...), "."))),
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	timers = append(timers, readbacks.Arm(assignment.ID, input.Since()))
	return rec.instruct(input, contract.CategoryInstruction, assignment.Words(),
		m.assignmentElements(ctx, input, assignment, state.Assigned), timers...)
}
