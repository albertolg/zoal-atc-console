package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The visual on vectors, cleared with the turn onto final.
//
// A visual clearance ends the vectors, and Tower is not handed an aircraft
// until it is on or turning onto its final, so clearing one on the downwind
// would leave it with nobody turning it in. Vectors for a visual approach are
// therefore flown to the final (FAA JO 7110.65 7-4-2, 5-9-1). A field reported
// in sight on the way is acknowledged, "roger, expect visual approach runway
// one two right", and the visual is cleared with the turn onto final: "turn
// left heading one five zero, cleared visual approach runway one two right".
//
// A runway with no instrument approach has no turn onto final to give
// (vectorsForVisual), so there the visual is cleared once the aircraft is
// headed in toward the final, on its base.

// visualWaitsForVectors is a field reported in sight by an arrival on vectors
// to a final, before the turn that clears the visual.
func (m *Module) visualWaitsForVectors(ctx context.Context, state State, input contract.Input) bool {
	vectoring := state.Vectoring
	if vectoring == nil || state.Approach != nil || state.HandedTo != "" {
		return false
	}
	f, procedure, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn {
		return false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return false
	}
	if !f.converging(ownship) || f.headingForDownwind(ownship, *vectoring) {
		// Flying away from the field: the base and the turn in are still to
		// come.
		return true
	}
	return procedure.Ident != ""
}

// turnOntoVectoredFinal is the turn onto final at the end of vectors: with the
// visual approach for a pilot who has reported the field and can be cleared
// for it, otherwise with the instrument approach the vectors were drawn on.
func (m *Module) turnOntoVectoredFinal(ctx context.Context, rec *recorder, state State, input contract.Input, f final, procedure contract.Procedure, runway string) (contract.Outcome, error) {
	if m.visualOnTurn(ctx, state, input, runway) {
		return m.turnOnVisual(ctx, rec, input, f, runway)
	}
	return m.turnOn(ctx, rec, state, input, f, procedure, runway, m.expectInsteadPreface(state, *state.Vectoring, procedure))
}

// visualOnTurn reports a turn onto final that clears the visual: the pilot has
// the field, and keeps clear of the ground by sight from there.
func (m *Module) visualOnTurn(ctx context.Context, state State, input contract.Input, runway string) bool {
	return state.FieldInSight && state.Withdrawn == nil && m.reportedVisual(ctx, input) && !m.visualHeld(ctx, input, runway, true)
}

// turnOnVisual is the intercept heading and the visual approach clearance with
// it.
func (m *Module) turnOnVisual(ctx context.Context, rec *recorder, input contract.Input, f final, runway string) (contract.Outcome, error) {
	ownship := input.World.Ownship
	heading := f.interceptHeading(ownship)
	assigned := f.interceptHeadingAssigned(heading)
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: "visual", Runway: runway, HeadingDeg: assigned,
		Turn:     turnWord(ownship.HeadingDeg, heading),
		SpeedKts: m.finalSpeed(ctx, input, f), At: input.Since(),
	}
	clearance.Phrase = contract.PhraseOf(visualInterceptWords(input.Flight.Callsign,
		clearance.Turn, assigned, clearance.SpeedKts, runway))
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// visualInterceptWords is the turn onto final with the visual approach: "turn
// left heading one five zero, cleared visual approach runway one two right".
func visualInterceptWords(callsign string, turn contract.TurnDirection, heading, speedKts int, runway string) contract.Words {
	parts := []contract.Words{headingClause(turn, heading),
		line("cleared_visual", "runway", spokenRunway(runway))}
	if speedKts > 0 {
		parts = append(parts, knotsToFiveMile(speedKts))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// vectorsForVisual runs an arrival onto the visual approach where the runway
// in use publishes no instrument approach at all, in weather a visual can be
// flown in (FAA JO 7110.65 7-4-2): "fly heading two five zero, vector for
// visual approach runway two five". It does the same where every approach
// published curves to the runway, or needs an authorisation the pilot does not
// have, because none of those has a final to fall back on. The pilot is told
// at identification to report the field, and it is pointed out on the way in
// (7-4-3, pointOutField).
//
// These vectors carry no turn onto final and no clearance of their own: the
// visual is cleared when the pilot reports the field, and a pilot who never
// does is not cleared for anything.
func (m *Module) vectorsForVisual(ctx context.Context, rec *recorder, state State, input contract.Input, field contract.Airport) (contract.Outcome, bool, error) {
	runway := state.Runway
	if runway == "" {
		runway, _ = m.runwayInUse(ctx, input)
	}
	published := field.Approaches(runway)
	if runway == "" || !m.reportedVisual(ctx, input) ||
		(len(published) > 0 && !curvedOnly(published) && !state.Unauthorised) {
		return contract.Outcome{}, false, nil
	}
	final, drawn := m.finalFor(ctx, input, runway, contract.Procedure{})
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	if !state.BrokenOff && onFinal(m.gapFor(ctx, input, final), final) {
		// Already on the runway's centreline, so there is nothing to vector it
		// to; it only has to report the field.
		return contract.Outcome{}, false, nil
	}
	return m.vectorToFinal(ctx, rec, state, input, final, contract.Procedure{}, runway, nil, true)
}
