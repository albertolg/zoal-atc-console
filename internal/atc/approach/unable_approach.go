package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// reasonUnable is the reason a clearance is withdrawn for that the pilot cannot fly.
const reasonUnable = "pilot_unable"

const (
	// unableAfter is how long after its readback a clearance can still be refused. A
	// cockpit that reads back by itself does so the moment the words have played, before
	// its pilot has looked at what they were cleared for. A minute is three miles at 180
	// knots, less than there is between the turn onto final and the glideslope.
	unableAfter = time.Minute
	// landingFt over the field, the height large aircraft fly the circuit at (AIM 4-3-3), or
	// flownDownFpm on the final, the approach is being flown, and leaving it is a missed
	// approach.
	landingFt    = 1500
	flownDownFpm = -300
)

// stillUnable is whether a clearance already read back can still be refused: shortly
// after the readback, with the approach not begun. The handoff to Tower ends it too, and
// Tower offers "Going around". A curved approach is left by its missed approach, because
// there is no heading off it.
func (m *Module) stillUnable(ctx context.Context, state State, input contract.Input) bool {
	cleared, ownship := state.Approach, input.World.Ownship
	if cleared == nil || cleared.Curved || cleared.ReadBackAt.IsZero() || input.Since().Sub(cleared.ReadBackAt) >= unableAfter {
		return false
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, cleared.Runway)
	if !expecting || curvedFinal(procedure) {
		return false
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	return drawn && ownship.AltitudeFtMSL >= float64(m.airportFor(ctx, input).ElevationFt+landingFt) &&
		(ownship.VerticalSpeedFpm > flownDownFpm || !f.established(ownship))
}

// unableApproach takes back an approach clearance the pilot says they cannot fly, and
// brings the aircraft round for another: "cancel approach clearance, turn left heading
// one niner five". The heading keeps it clear of the ground and of everybody (wayOut).
// Where none does it is acknowledged, and the next report decides.
func (m *Module) unableApproach(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Approach == nil {
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	timers := cancelOutstanding(state)
	rec.Add(eventApproachWithdrawn, approachWithdrawn{ID: state.Approach.ID, Reason: reasonUnable})
	acknowledged := func() (contract.Outcome, error) {
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign), timers...)
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Approach.Runway)
	if !expecting || curvedFinal(procedure) {
		return acknowledged()
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	if !drawn {
		return acknowledged()
	}
	ownship := input.World.Ownship
	vectoring := Vectoring{Runway: runway, Ident: procedure.Ident, AltitudeFt: f.joinAltitude(ownship)}
	level := ownship.HeadedFor(assignedLevel(state))
	if state.Approach.ReadBack {
		level = float64(m.levelOffAt(ctx, state, input, f))
	}
	leaving := state
	leaving.Approach, leaving.Vectoring, leaving.Assigned = nil, &vectoring, &Assignment{AltitudeFt: int(level)}
	heading, amended, clear := m.wayOut(ctx, leaving, input, f)
	if !clear {
		return acknowledged()
	}
	if state.Approach.ReadBack {
		if outcome, said, err := m.levelledOff(ctx, rec, state, input, f, heading, int(level), amended, timers); said || err != nil {
			return outcome, err
		}
		return acknowledged()
	}
	again := *rec
	again.Add(eventVectorsStarted, vectorsStarted{Vectoring: vectoring})
	state.Approach, state.Vectoring = nil, &vectoring
	outcome, said, err := m.assignHeading(ctx, &again, state, input, f, heading, amended, line("cancel_approach"))
	if err != nil {
		return contract.Outcome{}, err
	}
	if !said || outcome.Transmission == nil {
		return acknowledged()
	}
	outcome.Timers = append(outcome.Timers, timers...)
	outcome.Transmission.Elements = append(
		[]contract.Element{contract.Actionless(contract.ElementCancelApproach)}, outcome.Transmission.Elements...)
	return outcome, nil
}

// wayOut is the heading that takes an arrival off its approach: the way back to the
// final where nobody is in the way of it, and otherwise the smallest turn that is clear
// (headingClear), from which it is brought back once the other is gone (turnBack).
func (m *Module) wayOut(ctx context.Context, state State, input contract.Input, f final) (float64, vectorsAmended, bool) {
	ownship := input.World.Ownship
	heading, base := f.wayBack(ownship)
	planned := m.foresee(ctx, state, input, ownship.HeadedFor(assignedLevel(state)))
	for _, other := range m.others(ctx, input) {
		if planned.clearOf([]otherAircraft{other}, ownship.Vectored(heading), turnClearFor) {
			continue
		}
		turned, _, clear := m.headingClear(ctx, state, input, f, other)
		return turned, vectorsAmended{Away: other.Track.ID, At: input.Since()}, clear
	}
	return heading, vectorsAmended{Again: true, Base: base}, true
}

// levelOffAt is the level an arrival on its way down the approach is stopped at: the next
// whole thousand up, no lower than the final is joined at and no higher than it was going
// to.
func (m *Module) levelOffAt(ctx context.Context, state State, input contract.Input, f final) int {
	ownship := input.World.Ownship
	level := max(f.joinAltitude(ownship), int(math.Ceil((ownship.AltitudeFtMSL-100)/1000))*1000)
	if going := m.goingTo(ctx, state, input); going > 0 {
		return min(level, going)
	}
	return level
}

// levelledOff is unableApproach for a clearance already read back. The aircraft may have
// left its level for the approach, so the heading comes with one, separated along it:
// "cancel approach clearance, turn left heading one niner five, climb and maintain seven
// thousand". Nothing is said where no level is separated.
func (m *Module) levelledOff(ctx context.Context, rec *recorder, state State, input contract.Input, f final,
	heading float64, wanted int, amended vectorsAmended, timers []contract.TimerChange) (contract.Outcome, bool, error) {
	ownship, callsign := input.World.Ownship, input.Flight.Callsign
	ground := m.overVector(ctx, state, input, f, heading)
	if ground.refused {
		return contract.Outcome{}, false, nil
	}
	needFt := max(ground.needFt, m.lowestFurtherOn(ctx, input, f, heading, amended.Base))
	level, _ := m.clearLevelOver(ctx, input.OnHeading(heading), m.raisedOver(ctx, input, wanted, needFt), needFt)
	if level == 0 {
		return contract.Outcome{}, false, nil
	}
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: level, HeadingDeg: f.assignedHeading(heading),
		At: input.Since(), HeadingTrueDeg: heading, Turn: turnWord(ownship.HeadingDeg, heading),
	}
	assignment.Phrase = contract.PhraseOf(together(callsign, headingWords(callsign, assignment.Turn, assignment.HeadingDeg),
		assignWords(m.verbTo(ctx, input, level), level, m.airportFor(ctx, input))))
	rec.Add(eventVectorsStarted, vectorsStarted{Vectoring: Vectoring{Runway: f.runway, Ident: f.procedure.Ident, AltitudeFt: f.joinAltitude(ownship)}})
	rec.Add(eventVectorsAmended, amended)
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	elements := append([]contract.Element{contract.Actionless(contract.ElementCancelApproach)},
		m.assignmentElements(ctx, input, assignment, state.Assigned)...)
	outcome, err := rec.instruct(input, contract.CategoryInstruction, contract.Prefaced(assignment.Words(), line("cancel_approach")),
		elements, append(timers, readbacks.Arm(assignment.ID, input.Since()))...)
	return outcome, true, err
}
