package approach

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The turn onto final, given during the turn onto the base.
//
// Instructions normally wait while an aircraft turns (settling), but the turn
// onto final is timed by where the aircraft is going. The intercept alone is
// let through, and only where waiting for the roll-out would carry the
// aircraft onto final or through it. An extension, a three-sixty and a gap
// behind traffic all wait as usual.

// interceptInTheTurn turns an aircraft still turning onto the base it read
// back onto final, where waiting for it to roll out would be too late. The way back given
// after a turn for traffic, or after vectors that missed the final, is no base on record and
// can cross the final as a base does. One turned for traffic is left on that heading.
func (m *Module) interceptInTheTurn(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring, assigned := state.Vectoring, state.Assigned
	if vectoring == nil || !vectoring.AwayAt.IsZero() || state.Approach != nil || assigned == nil ||
		!assigned.ReadBack || assigned.Orbit || assigned.HeadingDeg == 0 || assigned.At.IsZero() {
		return contract.Outcome{}, false, nil
	}
	final, procedure, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn || procedure.Ident == "" {
		// A visual with no instrument approach is cleared on the pilot's
		// report of the field, not turned in.
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	// Where it is going: the heading it was given, which leads onto the final only
	// while it points at it.
	going := ownship
	going.HeadingDeg = assigned.HeadingTrueDeg
	if !final.converging(going) || !(final.positioned(going) || final.onItsBase(going, true)) {
		return contract.Outcome{}, false, nil
	}
	if final.headingForDownwind(going, *vectoring) || !vectoring.Base && !final.joinsInTimeOnceTurned(ownship) {
		// On its way to a downwind, or no base and too close in to be turned on.
		return contract.Outcome{}, false, nil
	}
	if final.tooHigh(going) || !final.waitingOvershoots(ownship, assigned.HeadingTrueDeg) {
		return contract.Outcome{}, false, nil
	}
	if m.turnOnWaits(ctx, state, input, final) {
		return contract.Outcome{}, false, nil
	}
	if !m.groundAllowsTurnOn(ctx, state, input, final, vectoring.Runway) {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.turnOntoVectoredFinal(ctx, rec, state, input, final, procedure, vectoring.Runway)
	return outcome, true, err
}

// expectInsteadPreface is the change of approach said before the clearance to
// an arrival vectored for the visual that has not reported the field and was
// not told at its base to expect the instrument approach instead (4-7-10).
func (m *Module) expectInsteadPreface(state State, vectoring Vectoring, procedure contract.Procedure) contract.Words {
	if vectoring.Visual && !state.FieldInSight && !vectoring.InstrumentExpected {
		return expectInsteadWords(procedure, vectoring.Runway)
	}
	return nil
}

// turnOntoFinal works a vectored arrival from its downwind through base and
// onto final, clearing it for the approach with the last turn.
func (m *Module) turnOntoFinal(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring := state.Vectoring
	if vectoring == nil || state.Approach != nil {
		return contract.Outcome{}, false, nil
	}
	final, procedure, drawn := m.vectoredApproach(ctx, input, *vectoring)
	ownship := input.World.Ownship
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	outbound, left := final.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	// visualOnly is a visual to a runway with no instrument approach: the
	// downwind and the base are flown to its centreline, but there is no
	// glidepath to be too high for and nothing to clear but the visual,
	// which waits for the pilot to report the field (7-4-3).
	visualOnly := procedure.Ident == ""
	if vectoring.Base && outbound > interceptMaxNM+baseOvershootNM {
		// On a base given beyond where final is joined: it would cross the
		// centreline with nowhere to be turned in, and nothing later turns it
		// back.
		return m.towardWindow(ctx, rec, state, input, final)
	}
	if !final.converging(ownship) || final.headingForDownwind(ownship, *vectoring) {
		// Flying away from the field: a downwind, or past the end of one.
		if outbound < final.gate(ownship)-1 {
			return m.towardGate(ctx, rec, state, input, final, *vectoring)
		}
		if visualOnly {
			return m.base(ctx, rec, state, input, final, *vectoring, procedure)
		}
		if final.tooHigh(ownship) && outbound < lastBaseNM {
			// Still coming down: the base waits until the aircraft can make
			// the glidepath from it.
			return contract.Outcome{}, false, nil
		}
		if final.tooHigh(ownship) {
			// At the end of the extension and still too high to turn in.
			if outcome, orbited, err := m.threeSixty(ctx, rec, state, input, final); orbited || err != nil {
				return outcome, true, err
			}
		}
		return m.base(ctx, rec, state, input, final, *vectoring, procedure)
	}
	if visualOnly {
		return contract.Outcome{}, false, nil
	}
	if !(final.positioned(ownship) || final.onItsBase(ownship, vectoring.Base)) ||
		(outbound < final.leastGate(ownship)-1 && math.Abs(left) > establishedNM &&
			!final.throughFinal(ownship) && !final.joinsInTimeOnceTurned(ownship)) {
		// Still on the downwind, short of where it turns in.
		return contract.Outcome{}, false, nil
	}
	if final.tooHigh(ownship) {
		// Send it out the other way, where there is room to lose the height in. Where there is
		// not, an extension would only be a turn away and a turn back, and the three-sixty is
		// used instead.
		if outcome, said, done, err := m.outOrRound(ctx, rec, state, input, final, extensionCovers(outbound, final.excessFt(ownship))); done || err != nil {
			return outcome, said, err
		}
		if final.established(ownship) {
			// It cannot come down from here, and the next report asks again.
			return contract.Outcome{}, false, nil
		}
	}
	if !final.joinsInTimeOnceTurned(ownship) && final.betterLater(ownship) && !final.throughFinal(ownship) {
		// On the base and still too far beside final: turned in now, it would
		// meet the course inside the approach gate or above the glideslope.
		// The base carries it closer, and moves the join further out.
		return contract.Outcome{}, false, nil
	}
	if m.turnOnWaits(ctx, state, input, final) {
		// Somebody on or turning onto the final too close ahead: the base
		// carries on, out the other way while extensions last, and the turn
		// waits for the gap.
		outcome, said, _, err := m.outOrRound(ctx, rec, state, input, final, true)
		return outcome, said, err
	}
	if !m.groundAllowsTurnOn(ctx, state, input, final, vectoring.Runway) {
		// The ground on the intercept is above the aircraft, or above the
		// glidepath where it meets the course. Go further out, where there is
		// more room over it, and failing that take the approach as published.
		if vectoring.Extensions < maxExtensions {
			if outcome, said, kept, err := m.assignLooked(ctx, rec, state, input, final, final.extendHeading(ownship),
				vectorsAmended{Extended: true}); said || kept || err != nil {
				return outcome, said, err
			}
		}
		return m.publishedInstead(ctx, rec, input, final, m.expectInsteadPreface(state, *vectoring, procedure))
	}
	// turnOntoVectoredFinal says any change of approach before the clearance
	// (4-7-10).
	outcome, err := m.turnOntoVectoredFinal(ctx, rec, state, input, final, procedure, vectoring.Runway)
	return outcome, true, err
}

// outOrRound sends an arrival back out the other way while extensions last, or round a
// three-sixty. One on its base goes round first where the turn out would carry it across the
// final: there it would meet the arrivals to a parallel, and has no room for its next base.
// Done is false where neither is given.
func (m *Module) outOrRound(ctx context.Context, rec *recorder, state State, input contract.Input, f final, outward bool) (outcome contract.Outcome, said, done bool, err error) {
	vectoring, ownship := state.Vectoring, input.World.Ownship
	outward = outward && vectoring.Extensions < maxExtensions
	beside := !vectoring.Base || f.turnsOutBeside(ownship)
	sentOut := func() (contract.Outcome, bool, bool, error) {
		outcome, said, kept, err := m.assignLooked(ctx, rec, state, input, f, f.extendHeading(ownship), vectorsAmended{Extended: true})
		return outcome, said, said || kept, err
	}
	if outward && beside {
		if outcome, said, done, err := sentOut(); done || err != nil {
			return outcome, said, done, err
		}
	}
	if outcome, orbited, err := m.threeSixty(ctx, rec, state, input, f); orbited || err != nil {
		return outcome, true, true, err
	}
	if outward && !beside {
		return sentOut()
	}
	return contract.Outcome{}, false, false, nil
}

// turnOn is the turn onto final and the approach clearance with it.
func (m *Module) turnOn(ctx context.Context, rec *recorder, state State, input contract.Input, f final, procedure contract.Procedure, runway string, preface contract.Words) (contract.Outcome, error) {
	ownship := input.World.Ownship
	heading := f.interceptHeading(ownship)
	assigned := f.interceptHeadingAssigned(heading)
	maintain, _ := m.interceptOver(ctx, input, f)
	maintain = m.levelUntilJoined(ctx, state, input, f, maintain)
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: string(procedure.Approach),
		Ident: procedure.Ident, Runway: runway, SpeedKts: m.finalSpeed(ctx, input, f),
		HeadingDeg: assigned, Turn: turnWord(ownship.HeadingDeg, heading), At: input.Since(), OffRoute: true,
	}
	if maintain > 0 {
		until := m.altitudeAt(ctx, input, maintain)
		clearance.Until = &until
	}
	clearance.Phrase = contract.PhraseOf(interceptWords(input.Flight.Callsign, clearance.Turn,
		assigned, maintain, clearance.SpeedKts, procedure, runway, m.airportFor(ctx, input)))
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, contract.Prefaced(clearance.Words(), preface), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}
