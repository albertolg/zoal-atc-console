package departure

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A radar vector is a heading this controller assigns.
//
// A vector is only safe if the controller knows where it is sending the
// aircraft and what is in the way. The vectors here are a heading on course,
// toward a point on the aircraft's own route or its destination (FAA JO 7110.65
// 5-6-2), given when a pilot asks or a radar-vectored departure owes one. Each
// is checked against traffic (turnHolds) and the ground (terrain.go) before it
// is given. Vectors for spacing and for a safety alert are built in spacing.go
// and separation.go. No vector is given to sequence arrivals.

// Vector is a heading this position has assigned.
type Vector struct {
	ID string `json:"id"`
	// HeadingDeg is magnetic, as it is said and as it is flown.
	HeadingDeg int `json:"headingDeg"`
	// Turn is the way its words turn the aircraft there; neither for "fly heading".
	Turn contract.TurnDirection `json:"turn,omitempty"`
	// Toward is the fix or airport the heading was computed for, which also
	// says in a log why the aircraft was turned.
	Toward string `json:"toward,omitempty"`
	contract.Phrase
	// Issued is when it went out, and decides which of the outstanding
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

// headingOnCourse is the heading that takes this aircraft to a point: the
// great-circle initial course, converted to magnetic. The variation is the
// departure field's, because a heading is flown on the compass where the
// aircraft is.
func headingOnCourse(from contract.AircraftState, to contract.Fix, field contract.Airport) (int, bool) {
	fromPosition := from.Position()
	position := to.Position()
	if !fromPosition.Usable() ||
		!position.Usable() {
		return 0, false
	}
	if !field.MagneticVariationKnown {
		// A true course said as a heading could be more than ten degrees wrong,
		// so none is given.
		return 0, false
	}
	course := fromPosition.BearingTo(to.Position())
	return assignableHeading(contract.SpokenHeadingDegrees(course - field.MagneticVariationDeg)), true
}

// assignableHeading is a heading rounded to the five-degree steps controllers
// assign: "fly heading two five zero", never "two four niner".
func assignableHeading(degrees int) int {
	rounded := ((degrees + 2) / 5 * 5) % 360
	if rounded <= 0 {
		// North is said as three six zero, never as zero zero zero.
		return 360
	}
	return rounded
}

// onCourse is the point this position turns an aircraft toward: the first fix
// on the cleared route, where the route names one this console can find, and
// the destination airport otherwise.
//
// The first fix comes first because the route starts there, and on a long
// flight the destination may lie in quite another direction.
//
// onRoute reports whether the point came off the cleared route. Only then may
// this position turn the aircraft without being asked.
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

// destination is where the aircraft is going, read from the strip rather than
// from what the pilot said.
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

// vector is a pilot asking to be turned on course. It is answered from the
// clearance and the map, and refused when neither gives a point to turn toward.
func (m *Module) vector(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if !state.Identified {
		// A vector is radar control, which needs the aircraft identified first.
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
// the first after it on the route not yet passed. Aiming at the route's first
// fix instead would cut out the rest of the procedure. Clear of the field it is
// the direct the vector would have ended in; closer in, a heading toward that
// fix.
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
// can carry one in the same transmission as the climb.
//
// mustBeOnRoute is what an unasked turn requires. A pilot who asks to be turned
// on course may be given a heading toward the destination when the route names
// no fix this console can find; an aircraft that did not ask is not turned
// toward one.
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

// resumeNavigation ends a vector and gives the aircraft back its own
// navigation. FAA JO 7110.65 5-6-2 wants the pilot told what to do next.
func (m *Module) resumeNavigation(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Vector == nil {
		if state.VectorHeld {
			// The turn it was owed is not wanted.
			rec.Add(eventVectorEnded, vectorEnded{})
		}
		// Never turned, so there is nothing to resume.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	rec.Add(eventVectorEnded, vectorEnded{ID: state.Vector.ID, SaidIn: input.TransmissionID()})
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
// A departure procedure published with a radar-vectored segment leaves the
// aircraft on its initial heading until this position turns it, so the vector
// is issued without being asked for. A strip that names no procedure at all
// gets the same turn, because the aircraft is on runway heading and its route
// starts somewhere else.
//
// There is none when the strip names a procedure that is flown as published, or
// one this field does not publish, when the route yields no fix, or when this
// position has already turned the aircraft.
func (m *Module) onVectors(ctx context.Context, state State, input contract.Input) (Vector, bool) {
	if state.Vector != nil {
		return Vector{}, false
	}
	procedure, strip, found := m.clearedSID(ctx, input)
	if !found {
		// No departure procedure at all: the aircraft is flying runway heading
		// with nothing to join, and is turned toward its first fix. A strip
		// that names a procedure this field does not publish is different. That
		// clearance cannot be read here, so no turn is guessed from it.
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
		// A procedure published as its name alone: the turn is toward the first
		// point on the route.
		return m.turnOnCourse(ctx, input, true)
	}
	return m.procedureVector(ctx, state, input, procedure, strip)
}

// procedureVector is the turn a procedure's own vector leg publishes: its
// heading, and the first fix after it, where the aircraft rejoins. Aiming at
// the route beyond would cut out the fixes in between.
//
// It is read off the aircraft's own runway, because every runway transition has
// a different vector leg and rejoin. An aircraft whose runway is not known gets
// no unasked turn, and can still ask for one. A runway whose transition
// publishes no vector leg is flown as published.
func (m *Module) procedureVector(ctx context.Context, state State, input contract.Input,
	procedure contract.Procedure, strip contract.Strip) (Vector, bool) {

	heading, rejoin, vectored := procedure.VectorSegment(state.DepartureRunway, strip.DepartureTransition)
	if !vectored {
		return Vector{}, false
	}
	if rejoin == "" {
		// Vectors and nothing after them: the procedure ends where ATC takes
		// over, and the route's first fix is where it goes. The heading is
		// computed toward that fix; the vector leg's own heading is the
		// runway's and may point away from it.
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
	heading = assignableHeading(heading)
	assigned := Vector{
		ID: input.TransmissionID(), HeadingDeg: heading, Toward: rejoin, Issued: input.Since(),
		Procedure: procedure.Ident,
		Phrase:    contract.PhraseOf(vectorWords(input.Flight.Callsign, heading, rejoin)),
	}
	return assigned, true
}

// clearedSID is the departure procedure on the strip, as this field publishes
// it. None is returned for one this field does not publish.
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

// A vector ends once the aircraft is this many miles from the field and feet
// above it, far enough out and high enough to navigate to its fix on its own.
const (
	directAfterNM      = 5
	directAboveFieldFt = 3000
)

// endVector ends a vector with the instruction that says what comes next (FAA
// JO 7110.65 5-6-2). Once the aircraft is clear of the field it is told
// "proceed direct SELES, resume own navigation". A vector to the fix where a
// published departure continues ends with the procedure resumed: "proceed
// direct VIVET, resume the DEDKI five departure".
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

// clearOfField reports an aircraft far enough out and high enough to navigate
// on its own.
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
