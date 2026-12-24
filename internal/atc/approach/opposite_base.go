package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Two arrivals turning onto one final from its two sides.
//
// "Provide a minimum of 1,000 feet vertical separation between aircraft on
// opposite base legs unless another form of approved separation is established
// during turn-on to final approach" (FAA JO 7110.65 5-9-1). This position
// brought every arrival down to the altitude its approach is joined at as soon
// as it had it, so two on opposite downwinds were at one altitude for the turn
// that points them at each other. Into Washington on 13 December that was
// answered with an alert to each (A86).
//
// The one behind in the sequence is kept a thousand feet above, with "expect
// lower", until the one ahead is on the final. Where both are down already, it
// is the base that waits: the downwind is carried on until the one ahead has
// turned in.

const (
	// oppositeBaseNM is how close behind the arrival ahead, in flying miles,
	// the two are on their bases at about the same time.
	oppositeBaseNM = 10.0
	// besideFinalNM is how far off the course an arrival has to be to be on a
	// side of it at all.
	besideFinalNM = 1.0
	// oppositeBaseFt is 5-9-1's thousand feet.
	oppositeBaseFt = 1000
)

// oppositeAhead is the arrival ahead in the sequence, still to turn onto this
// final from its other side.
func (m *Module) oppositeAhead(ctx context.Context, input contract.Input, f final) (contract.Track, bool) {
	ownship := input.World.Ownship
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if math.Abs(left) < besideFinalNM {
		return contract.Track{}, false
	}
	leader, gap, found := m.sequenceLeader(ctx, input, f)
	if !found || gap > oppositeBaseNM {
		return contract.Track{}, false
	}
	out, across := f.position(leader.LatitudeDeg, leader.LongitudeDeg)
	if out <= 0 || math.Abs(across) < besideFinalNM || math.Abs(across) > interceptLateralNM ||
		math.Signbit(across) == math.Signbit(left) {
		return contract.Track{}, false
	}
	return leader, true
}

// stepped is how low an arrival may be brought for the one turning in ahead of
// it from the other side: a thousand feet above where its approach is joined,
// and the altitude itself with nobody there, or where it is below that already.
func (m *Module) stepped(ctx context.Context, state State, input contract.Input, f final, joinFt int) int {
	above := joinFt + oppositeBaseFt
	if assigned, known := assignedLevel(state); (known && assigned < above) || input.World.Ownship.AltitudeFtMSL < float64(above) {
		return joinFt
	}
	if _, opposite := m.oppositeAhead(ctx, input, f); opposite {
		return above
	}
	return joinFt
}

// steppedAbove reports a level still kept from this arrival by one turning in
// ahead of it from the other side.
func (m *Module) steppedAbove(ctx context.Context, state State, input contract.Input, wantedFt int) bool {
	f, drawn := m.boundFor(ctx, state, input)
	if !drawn {
		f, drawn = m.expectedFinal(ctx, state, input)
	}
	if !drawn || input.World.Ownship.AltitudeFtMSL < float64(wantedFt+oppositeBaseFt)-maintainWithinFt {
		return false
	}
	_, opposite := m.oppositeAhead(ctx, input, f)
	return opposite
}

// expectedFinal is the final of the approach an arrival not yet on vectors was
// told to expect.
func (m *Module) expectedFinal(ctx context.Context, state State, input contract.Input) (final, bool) {
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if !expecting {
		return final{}, false
	}
	return m.finalFor(ctx, input, runway, procedure)
}

// baseWaits reports a base that would turn this arrival toward another at its
// own altitude, coming in ahead of it from the other side, or in too
// close to one on the final or turning onto it.
func (m *Module) baseWaits(ctx context.Context, state State, input contract.Input, f final) bool {
	ownship := input.World.Ownship
	outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if state.Emergency != nil || outbound >= lastBaseNM-2 {
		// An aircraft in distress waits for nobody, and a downwind is not
		// carried past the last base.
		return false
	}
	if f.turnsInClose(input) {
		return true
	}
	leader, opposite := m.oppositeAhead(ctx, input, f)
	return opposite && math.Abs(leader.AltitudeFtMSL-ownship.AltitudeFtMSL) < oppositeBaseFt
}

// An arrival that has missed its turn is turned again.
//
// The base is given once and a downwind is corrected three times, so nothing
// was left for an arrival those did not bring onto final. Into Washington
// RPA4342 and ASH4040 flew through the final and on past the field, and for
// seventeen minutes heard nothing but traffic (A86). A controller who sees an
// arrival going nowhere takes it round: a new downwind, or a base from where it
// is.

const (
	// leadsWithin is how far ahead vectors are looked along, and leadsSample
	// how finely.
	leadsWithin = 10 * time.Minute
	leadsSample = 10 * time.Second
	// nearDownwindEndNM is passing close enough to the end of the downwind to
	// be flying it.
	nearDownwindEndNM = 3.0
)

// leadsToFinal reports an arrival whose present track brings it across final
// where it may be joined, to the end of its downwind, or is still carrying it
// out to lose height or to make room.
func (f *final) leadsToFinal(ownship contract.AircraftState) bool {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if !f.converging(ownship) && outbound < lastBaseNM && math.Abs(left) <= interceptLateralNM {
		return true
	}
	east, north := f.downwindEnd(ownship, f.gate(ownship))
	end := geo.At(
		f.thresholdLat+north/metersPerDegreeLatitude,
		f.thresholdLon+east/(metersPerDegreeLatitude*math.Cos(f.thresholdLat*math.Pi/180)))
	path := ownship.Straight()
	for elapsed := time.Duration(0); elapsed <= leadsWithin; elapsed += leadsSample {
		at := path(elapsed)
		out, beside := f.position(at.LatitudeDeg, at.LongitudeDeg)
		crossed := math.Abs(beside) < establishedNM || math.Signbit(beside) != math.Signbit(left)
		if crossed {
			return out >= interceptMinNM && out <= interceptMaxNM+baseOvershootNM
		}
		if at.DistanceNM(end) <= nearDownwindEndNM {
			return true
		}
	}
	return false
}

// turnAgain gives an arrival whose vectors no longer lead to final new ones,
// once it has had the time to fly the last.
func (m *Module) turnAgain(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring, assigned := state.Vectoring, state.Assigned
	if vectoring == nil || state.Approach != nil || assigned == nil || assigned.HeadingDeg == 0 || assigned.Orbit ||
		input.Since().Sub(assigned.At) < turningWindow {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	f, _, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn || ownship.GroundspeedKts <= 0 || f.leadsToFinal(ownship) {
		return contract.Outcome{}, false, nil
	}
	heading, base := f.downwindHeading(ownship), false
	if outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg); outbound > lastBaseNM {
		heading, base = f.windowHeading(ownship), true
	} else if f.pastDownwind(ownship) {
		heading, base = f.baseHeading(ownship), true
	}
	if assigned.HeadingDeg == f.assignedHeading(heading) {
		// The heading it has is the right one, and it is not flying it:
		// offVectors's to say.
		return contract.Outcome{}, false, nil
	}
	return m.assignHeading(ctx, rec, state, input, f, heading, vectorsAmended{Again: true, Base: base})
}
