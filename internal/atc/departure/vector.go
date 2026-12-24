package departure

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A radar vector is a heading this controller assigns, and the whole question
// is what it may assign one for.
//
// DEP-VECTOR-001 refused every vector, and the reason it gave is still true for
// most of them: "a vector is only safe if the controller knows where it is
// sending the aircraft and what is in the way", and this console holds no route
// for an airborne aircraft and predicts no conflict between any two. A vector
// issued to sequence an arrival, to miss traffic, or to keep an aircraft inside
// a procedure's protected area is a vector this console cannot justify, and it
// still issues none of those.
//
// What it can justify is the one it can compute from facts it holds: the
// aircraft is going to an airport, the airport is at a known place, and a
// heading toward it is a heading on course. That is a real instruction — FAA
// JO 7110.65 5-6-2's "fly heading" — and its safety argument is that it sends
// the aircraft where it was already going rather than somewhere this controller
// has reasoned about. It carries no separation claim, and nothing in it implies
// the sky ahead is clear.
//
// So: a heading on course, given when a pilot asks for one, and taken back when
// they ask for that. Never a heading for traffic, and never a heading for
// sequence.

// Vector is a heading this position has assigned.
type Vector struct {
	ID string `json:"id"`
	// HeadingDeg is magnetic, as it is said and as it is flown.
	HeadingDeg int `json:"headingDeg"`
	// Toward is what the heading was computed for, in the controller's own
	// words, so a log says why an aircraft was turned.
	Toward string `json:"toward,omitempty"`
	contract.Phrase
	// Issued is when it went out, and is what decides which of two outstanding
	// instructions a pilot is reading back.
	Issued time.Time `json:"issued"`

	Heard     bool  `json:"heard,omitempty"`
	ReadBack  bool  `json:"readBack,omitempty"`
	Reminders uint8 `json:"reminders,omitempty"`
	// Own is the vector's words alone, where Text also carries the climb it
	// went out with, and OwnSaid the same in every other language. A terrain
	// alert replaces that climb, and a reminder of the vector must not say the
	// level it replaced.
	Own     string                       `json:"own,omitempty"`
	OwnSaid map[contract.Language]string `json:"ownSaid,omitempty"`

	// Procedure is the SID whose published path Toward rejoins, where the
	// vector was read off a procedure that continues after it. Empty for a
	// vector toward the route's first fix.
	Procedure string `json:"procedure,omitempty"`
	// Direct is the vector ended: the aircraft told to proceed direct to the
	// fix it was turned toward, and to navigate on its own from there.
	Direct bool `json:"direct,omitempty"`
	// Spacing is the track a vector for spacing opens the gap behind. It ends
	// when that aircraft is no longer a factor, not when the aircraft is clear
	// of the field.
	Spacing string `json:"spacing,omitempty"`
	// Alert is a turn a safety alert gave, which ends when that encounter is
	// over rather than when the aircraft is no longer in trail.
	Alert bool `json:"alert,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (v *Vector) awaited() string {
	if v == nil || v.ReadBack {
		return ""
	}
	return v.ID
}

// within is the vector given as part of a longer transmission.
func (v *Vector) within(id string, whole contract.Words) Vector {
	out := *v
	out.Own, out.OwnSaid = out.Text, out.Said
	out.ID, out.Phrase = id, contract.PhraseOf(whole)
	return out
}

// headingOnCourse is the heading that takes this aircraft to the airport it is
// going to.
//
// It is the great-circle initial course, converted to magnetic with the field's
// own variation, because a heading is flown against the aeroplane's compass and
// a controller that said a true course would be turning it several degrees
// wrong at this latitude.
// The variation is the departure field's own, read off its runway numbers. It
// used to be the destination's, which was right when the only thing this
// position could turn an aircraft toward was the destination and is wrong now:
// a heading is flown on the aeroplane's compass where the aeroplane is, and
// where it is, is here. A fix carries no variation of its own at all.
func headingOnCourse(from contract.AircraftState, to contract.Fix, field contract.Airport) (int, bool) {
	fromPosition := from.Position()
	position := to.Position()
	if !fromPosition.Usable() ||
		!position.Usable() {
		return 0, false
	}
	if !field.MagneticVariationKnown {
		// A true course said as a heading is a turn several degrees wrong, and
		// at this latitude more than ten. Saying nothing is the smaller error.
		return 0, false
	}
	course := fromPosition.BearingTo(to.Position())
	return assignableHeading(contract.SpokenHeadingDegrees(course - field.MagneticVariationDeg)), true
}

// assignableHeading is a heading rounded the way a controller assigns one.
//
// Vectors are given and flown in five-degree steps: "fly heading two five
// zero", never "two four niner". The great-circle course is exact to a fraction
// of a degree and saying it that way is the console reading out its own
// arithmetic rather than controlling an aeroplane — a crew given 249 winds 249
// into the heading bug and flies a heading no controller would have issued, and
// a pilot reading it back as the 250 they expected to hear has their readback
// called wrong over one degree.
//
// The degree it costs is nothing. A heading is flown to within a couple of
// degrees by hand and this vector's whole justification is that it points at
// the airport the aircraft is already going to, which is not a claim that needs
// four significant figures.
func assignableHeading(degrees int) int {
	rounded := ((degrees + 2) / 5 * 5) % 360
	if rounded <= 0 {
		// North is said as three six zero, never as zero zero zero.
		return 360
	}
	return rounded
}

// onCourse is the point this position turns an aircraft toward, and what to
// call it on the radio.
//
// The first fix on the cleared route, where the route names one this console
// can find, and the destination airport otherwise.
//
// The order is what a vector is for. A departure off a radar-vectored SID is
// being turned onto its route, and its route starts at a fix a few dozen miles
// away — TUKIR, out of "DCT TUKIR Q806 ILUSI TICAT1". The destination is a
// different thing that happens to lie in roughly the same direction on a short
// flight and does not on a long one, and the aircraft this was found on was
// given a heading toward Hamilton when what it wanted was a heading toward
// TUKIR. Both are "on course" in the loose sense. Only one of them is the
// instruction.
//
// The destination remains the answer when the route is empty, when it names
// nothing recognisable, or when the fix cannot be resolved, because a heading
// toward where the aircraft is going is still better than no vector at all.
// onRoute reports whether the point came off the aircraft's cleared route,
// which is what separates a turn this position may make unasked from one it may
// only make when a pilot asks for it.
func (m *Module) onCourse(ctx context.Context, input contract.Input) (point contract.Fix, onRoute bool, known bool) {
	strip, onTheBoard := m.cleared(ctx, input)
	if onTheBoard && m.fixes != nil {
		if ident := contract.FirstRouteFix(strip.Route); ident != "" {
			ownship := input.World.Ownship
			fix, found, err := m.fixes.Fix(ctx, ident,
				ownship.LatitudeDeg, ownship.LongitudeDeg)
			if err == nil && found {
				if fixPosition := fix.Position(); fixPosition.Usable() {
					return fix, true, true
				}
			}
		}
	}
	airport, found := m.destination(ctx, input)
	if !found {
		return contract.Fix{}, false, false
	}
	return contract.Fix{
		Ident:       airport.ICAO,
		LatitudeDeg: airport.LatitudeDeg, LongitudeDeg: airport.LongitudeDeg,
	}, false, true
}

// destination is where the aircraft is going, as the clearance says rather than
// as the pilot does.
//
// The strip is the fact: the position that cleared this flight wrote the limit
// down, and a controller turning an aircraft toward somewhere it heard on the
// radio would be flying it on hearsay.
func (m *Module) destination(ctx context.Context, input contract.Input) (contract.Airport, bool) {
	strip, onTheBoard := m.cleared(ctx, input)
	if !onTheBoard || strip.DestinationICAO == "" || m.airports == nil {
		return contract.Airport{}, false
	}
	airport, found, err := m.airports.Airport(ctx, strip.DestinationICAO)
	if err != nil || !found {
		return contract.Airport{}, false
	}
	return airport, true
}

// vector is a pilot asking to be turned on course.
//
// It is answered from the clearance and the map, and it is refused rather than
// guessed at when either is missing: a heading invented for an aircraft whose
// destination this console cannot find is a turn into nowhere in particular.
func (m *Module) vector(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if !state.Identified {
		// A vector is radar control, and this position has not said it has the
		// aircraft on radar.
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign, m.standard(ctx, input)))
	}
	assigned, rejoining := m.towardTheProcedure(ctx, state, input)
	if !rejoining {
		onCourse, computed := m.turnOnCourse(ctx, input, false)
		if !computed {
			return rec.speak(input, contract.CategoryAdvisory, unableVectorWords(callsign))
		}
		assigned = onCourse
	}
	if !m.turnHolds(ctx, state, input, assigned) {
		return rec.speak(input, contract.CategoryAdvisory, unableTurnTrafficWords(callsign))
	}
	climbTo, safe := m.overGround(ctx, state, input, assigned, assignedAltitude(state))
	if !safe {
		return rec.speak(input, contract.CategoryAdvisory, unableTurnTerrainWords(callsign))
	}
	return m.issueTurn(ctx, rec, input, assigned, climbTo)
}

// towardTheProcedure answers a pilot asking for vectors or direct while on a
// departure's own vector: toward the fix where the procedure is rejoined, or
// the first after it on the route not yet passed — never past the procedure to
// the route beyond it. Clear of the field it is the direct the vector would
// have ended in; closer in, a heading toward that fix.
//
// Off CYYZ 33R on the AVSEP seven, ACA122 was given "fly heading three four
// zero, vectors to TETAD", never turned, and asked for direct AVSEP. It was
// told "fly heading three two zero, vectors to MUSIT" — the first fix after the
// procedure, a hundred and forty miles on — and then "proceed direct MUSIT,
// resume own navigation", with TETAD and AVSEP cut out.
func (m *Module) towardTheProcedure(ctx context.Context, state State, input contract.Input) (Vector, bool) {
	current := state.Vector
	if current == nil || current.Direct || current.Procedure == "" || current.Toward == "" ||
		current.Spacing != "" || current.Alert {
		return Vector{}, false
	}
	toward := m.aheadOnRoute(ctx, input, current.Toward)
	if m.clearOfField(ctx, input) {
		return directAhead(input, toward, *current), true
	}
	fix, found := m.fix(ctx, input, toward)
	field, issue := m.field(ctx, input)
	if !found || issue != "" {
		return Vector{}, false
	}
	heading, computed := headingOnCourse(input.World.Ownship, fix, field)
	if !computed {
		return Vector{}, false
	}
	turned := Vector{
		ID: input.TransmissionID(), HeadingDeg: heading, Toward: toward, Issued: input.Since(),
	}
	if toward == current.Toward {
		turned.Procedure = current.Procedure
	}
	turned.Phrase = contract.PhraseOf(vectorWords(input.Flight.Callsign, heading, toward))
	return turned, true
}

// turnOnCourse builds the vector without speaking it, so that identification
// can carry one in the same breath as the climb.
//
// mustBeOnRoute is what an unasked turn requires. A pilot who asks to be turned
// on course is answered with a heading toward where they are going even when
// the route names nothing this console can find — they asked, and the
// destination is a real answer. Turning an aircraft that asked for nothing
// toward an airport several hundred miles away is this console deciding to fly
// somebody, which is the thing DEP-VECTOR-001 refuses to do.
func (m *Module) turnOnCourse(ctx context.Context, input contract.Input, mustBeOnRoute bool) (Vector, bool) {
	toward, onRoute, known := m.onCourse(ctx, input)
	if !known || (mustBeOnRoute && !onRoute) {
		return Vector{}, false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return Vector{}, false
	}
	heading, computed := headingOnCourse(input.World.Ownship, toward, field)
	if !computed {
		return Vector{}, false
	}
	assigned := Vector{
		ID: input.TransmissionID(), HeadingDeg: heading,
		Toward: toward.Ident, Issued: input.Since(),
		Phrase: contract.PhraseOf(vectorWords(input.Flight.Callsign, heading, toward.Ident)),
	}
	return assigned, true
}

// resumeNavigation gives the aircraft back its own navigation.
//
// A vector is this controller flying the aeroplane, and it lasts until somebody
// says it does not. FAA JO 7110.65 5-6-2 wants the pilot told what to do next,
// which here is the only thing this console can say: fly your own route again.
func (m *Module) resumeNavigation(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Vector == nil {
		if state.VectorHeld {
			// The turn it was owed is not wanted any more.
			rec.Add(eventVectorEnded, vectorEnded{})
		}
		// Nothing to resume from. Saying "resume own navigation" to an aircraft
		// that was never turned tells it something changed when nothing did.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	rec.Add(eventVectorEnded, vectorEnded{ID: state.Vector.ID})
	return rec.instruct(input, contract.CategoryInstruction, resumeNavigationWords(callsign), resumeNavigation(),
		endsVectorClock(state)...)
}

// endsVectorClock is the readback timer to cancel when a vector ends: none,
// where a climb that has not come back yet went out in the same transmission
// and the clock is still its.
func endsVectorClock(state State) []contract.TimerChange {
	if state.Vector == nil || state.sharesVector() {
		return nil
	}
	return []contract.TimerChange{readbacks.Cancel(state.Vector.ID)}
}

// onVectors is the turn a radar-vectored SID is waiting for.
//
// A departure procedure published with a radar-vectored segment and no
// transitions is the file saying, in the only way it can, that the aeroplane
// flies the initial climb and then this position tells it where to go. CYOW4 is
// exactly that: six runways, a seven-hundred-and-eighty-foot initial climb, and
// nothing after it. A pilot who flies it and hears only "radar contact" has
// been left on a runway heading with a route they cannot join.
//
// So the vector is issued rather than waited for, and only here. It is not this
// controller deciding to turn somebody: the procedure says a turn is owed, the
// clearance says where to, and both were published before the aeroplane left
// the ground. Everything DEP-VECTOR-001 still refuses — a vector for traffic,
// for sequence, to hold an aircraft inside a procedure — needs a judgement this
// console does not make, and none of them is this.
//
// A strip that names no procedure at all is the same turn for the same reason:
// the aircraft is on a runway heading and its route starts somewhere else.
//
// Silent when the strip names a procedure that is flown as published, or one
// this field does not publish, when the route yields no fix, or when this
// position has already turned the aircraft. A vector nobody can justify is not issued for the sake of saying
// something.
func (m *Module) onVectors(ctx context.Context, state State, input contract.Input) (Vector, bool) {
	if state.Vector != nil {
		return Vector{}, false
	}
	procedure, strip, found := m.clearedSID(ctx, input)
	if !found {
		// No departure procedure at all. An IFR departure cleared "as filed"
		// from a field whose route starts at a fix is flying runway heading
		// with nothing to join, which is the departure a radar position turns
		// toward its first point. Out of Montreal on 25 October, cleared with
		// no SID because no runway was in use, AC21 heard "radar contact,
		// climb and maintain one two thousand" and kept flying 048 with FAWNS
		// behind it to the southwest. A strip that names a procedure this
		// field does not publish is not this case: that is a clearance
		// nobody here can read, and it is not turned on a guess.
		if cleared, onTheBoard := m.cleared(ctx, input); onTheBoard &&
			strings.TrimSpace(cleared.DepartureProcedure) == "" {
			return m.turnOnCourse(ctx, input, true)
		}
		return Vector{}, false
	}
	if !procedure.RadarVectored {
		return Vector{}, false
	}
	if len(procedure.Segments) == 0 {
		// A procedure published as its name alone: the turn is toward the
		// first point on the route, which is all there is to aim at.
		return m.turnOnCourse(ctx, input, true)
	}
	return m.procedureVector(ctx, state, input, procedure, strip)
}

// procedureVector is the turn a procedure's own vector leg publishes.
//
// P13: off CYYZ 33L on DEDKI5 with the MIGLO transition, this position said
// "fly heading zero eight zero, vectors to MIGLO" — its own course to the far
// end of the route, cutting out VIVET, DUVAK, PUTON, DEDKI and SANIN. The
// procedure publishes both halves of the instruction: its VM leg is heading
// 345, and the first fix after it is VIVET, where the aircraft rejoins.
//
// Read off the aircraft's own runway, because every runway transition has a
// different vector leg and a different rejoin. An aircraft whose runway this
// position was never told gets no unasked turn at all rather than one read off
// somebody else's runway; it can still ask for one. A runway whose transition
// publishes no vector leg is flown on its own and is not turned.
func (m *Module) procedureVector(ctx context.Context, state State, input contract.Input,
	procedure contract.Procedure, strip contract.Strip) (Vector, bool) {

	heading, rejoin, vectored := procedure.VectorSegment(state.DepartureRunway, strip.DepartureTransition)
	if !vectored {
		return Vector{}, false
	}
	if rejoin == "" {
		// Vectors and nothing after them, like CYOW4: the procedure ends
		// where ATC takes over, and the route's first fix is where it goes.
		// The heading is toward that fix. The vector leg's own heading is the
		// runway's — CYOW4 off 07 publishes 071 — and pairing it with a fix
		// that is somewhere else sent an aircraft out of Ottawa on "heading
		// zero seven one, vectors to TUKIR" with TUKIR behind it to the
		// southwest.
		return m.turnOnCourse(ctx, input, true)
	}
	if heading == 0 {
		// The leg publishes no heading; turn toward the rejoin fix.
		fix, found := m.fix(ctx, input, rejoin)
		field, issue := m.field(ctx, input)
		if !found || issue != "" {
			return Vector{}, false
		}
		computed, ok := headingOnCourse(input.World.Ownship, fix, field)
		if !ok {
			return Vector{}, false
		}
		heading = computed
	}
	// Published or worked out, a heading is assigned in five-degree steps.
	// Off CYYZ 05 AVSEP7 publishes heading 047 to KEDSI, and the pilot heard
	// "fly heading zero four seven" (P41).
	heading = assignableHeading(heading)
	assigned := Vector{
		ID: input.TransmissionID(), HeadingDeg: heading, Toward: rejoin, Issued: input.Since(),
		Procedure: procedure.Ident,
		Phrase:    contract.PhraseOf(vectorWords(input.Flight.Callsign, heading, rejoin)),
	}
	return assigned, true
}

// clearedSID is the departure procedure on the strip, as this field publishes
// it.
//
// Both halves are read rather than assumed. The strip says which procedure the
// aircraft was cleared for, and the field's own published procedures say what
// that procedure is; a departure cleared on a SID this field does not publish
// is not one to invent a turn for.
func (m *Module) clearedSID(ctx context.Context, input contract.Input) (contract.Procedure, contract.Strip, bool) {
	strip, onTheBoard := m.cleared(ctx, input)
	if !onTheBoard || strings.TrimSpace(strip.DepartureProcedure) == "" {
		return contract.Procedure{}, contract.Strip{}, false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Procedure{}, contract.Strip{}, false
	}
	wanted := strings.ToUpper(strings.TrimSpace(strip.DepartureProcedure))
	for _, procedure := range field.Procedures {
		if procedure.Kind != contract.ProcedureSID {
			continue
		}
		if strings.ToUpper(strings.TrimSpace(procedure.Ident)) == wanted {
			return procedure, strip, true
		}
	}
	return contract.Procedure{}, contract.Strip{}, false
}

// fix is a published fix by name, nearest the aircraft.
func (m *Module) fix(ctx context.Context, input contract.Input, ident string) (contract.Fix, bool) {
	if m.fixes == nil {
		return contract.Fix{}, false
	}
	ownship := input.World.Ownship
	fix, found, err := m.fixes.Fix(ctx, ident, ownship.LatitudeDeg, ownship.LongitudeDeg)
	if err != nil || !found {
		return contract.Fix{}, false
	}
	if fixPosition := fix.Position(); !fixPosition.Usable() {
		return contract.Fix{}, false
	}
	return fix, true
}

// A vector ends once the aircraft is clear of the field: far enough out and
// high enough that its own navigation to the fix it was turned toward is no
// longer this position's to steer.
const (
	directAfterNM      = 5
	directAboveFieldFt = 3000
)

// endVector ends a vector with the instruction that says what comes next.
//
// A vector is this position flying the aeroplane, and it lasts until it is
// ended (FAA JO 7110.65 5-6-2): the pilot is told where to go from here. Out of
// Ottawa on CYOW4 the aircraft was given "fly heading three two zero, vectors
// to SELES" and then nothing — a vectors-only departure whose vector never
// ended. Once it is clear of the field the controller says "proceed direct
// SELES, resume own navigation", and the filed route is the pilot's again. A
// vector to the fix where a published departure continues ends with the
// procedure resumed: "proceed direct VIVET, resume the DEDKI five departure".
func (m *Module) endVector(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vector := state.Vector
	if vector == nil || vector.Direct || !vector.ReadBack {
		return contract.Outcome{}, false, nil
	}
	if vector.Spacing != "" {
		return m.endSpacingVector(ctx, rec, state, input)
	}
	if vector.Toward == "" {
		return contract.Outcome{}, false, nil
	}
	if !m.clearOfField(ctx, input) {
		return contract.Outcome{}, false, nil
	}
	direct := directAhead(input, m.aheadOnRoute(ctx, input, vector.Toward), *vector)
	if !m.turnHolds(ctx, state, input, direct) {
		// The vector stands until the turn to the fix keeps the traffic clear.
		return contract.Outcome{}, false, nil
	}
	climbTo, safe := m.overGround(ctx, state, input, direct, assignedAltitude(state))
	if !safe {
		// Nor while the ground on the way to it is too high.
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.issueTurn(ctx, rec, input, direct, climbTo)
	return outcome, true, err
}

// clearOfField reports an aircraft far enough out and high enough that its own
// navigation is no longer this position's to steer.
func (m *Module) clearOfField(ctx context.Context, input contract.Input) bool {
	field, issue := m.field(ctx, input)
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if issue != "" || !ownshipPosition.Usable() ||
		!fieldPosition.Usable() {
		return false
	}
	away := see(ownship, field.LatitudeDeg, field.LongitudeDeg)
	return away.DistanceNM >= directAfterNM && ownship.AltitudeFtMSL >= field.ElevationFt+directAboveFieldFt
}

// directAhead ends a vector with "proceed direct": to the fix it was turned
// toward, or to the first after it on the route the aircraft has not passed.
func directAhead(input contract.Input, toward string, vector Vector) Vector {
	procedure := vector.Procedure
	if toward != vector.Toward {
		// Past the fix where the procedure was rejoined, the aircraft is on
		// its route rather than resuming the departure.
		procedure = ""
	}
	direct := Vector{
		ID: input.TransmissionID(), Toward: toward, Procedure: procedure,
		Direct: true, Issued: input.Since(),
		Phrase: contract.PhraseOf(directWords(input.Flight.Callsign, toward, procedure)),
	}
	return direct
}
