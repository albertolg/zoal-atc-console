package approach

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Two arrivals turning onto one final from its two sides.
//
// "Provide a minimum of 1,000 feet vertical separation between aircraft on
// opposite base legs unless another form of approved separation is established
// during turn-on to final approach" (FAA JO 7110.65 5-9-1).
//
// The one behind in the sequence is kept a thousand feet above, with "expect
// lower", until the one ahead is on the final. Where both are down already,
// the base waits: the downwind is carried on until the one ahead has turned
// in.

const (
	// oppositeBaseNM is how close behind the arrival ahead, in flying miles,
	// the two are on their bases at about the same time.
	oppositeBaseNM = 10.0
	// abreastNM is how close two arrivals from the two sides are in flying miles
	// before which of them is ahead is not read off the miles. Each turn either
	// is given changes them, so each could find itself ahead in its own turn.
	abreastNM = 5.0
	// besideFinalNM is how far off the course an arrival has to be to be on a
	// side of it at all.
	besideFinalNM = 1.0
	// oppositeBaseFt is 5-9-1's thousand feet.
	oppositeBaseFt = 1000
)

// oppositeAhead is the arrival ahead in the sequence, still to turn onto this
// final from its other side.
//
// Of two abreast, the one with the lower flight ID is ahead, whoever has the
// fewer miles: both decisions then agree, and go on agreeing as they turn.
func (m *Module) oppositeAhead(ctx context.Context, input contract.Input, f final) (contract.Track, bool) {
	ownship := input.World.Ownship
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if math.Abs(left) < besideFinalNM {
		return contract.Track{}, false
	}
	opposite := func(track contract.Track) bool {
		out, across := f.position(track.LatitudeDeg, track.LongitudeDeg)
		return out > 0 && math.Abs(across) >= besideFinalNM && math.Abs(across) <= interceptLateralNM &&
			math.Signbit(across) != math.Signbit(left)
	}
	own, arrivals := f.ownMiles(ownship), m.sequence(ctx, input, f)
	for _, other := range arrivals {
		if math.Abs(own-other.miles) <= abreastNM && opposite(other.track) && other.track.FlightID < input.Flight.ID {
			return other.track, true
		}
	}
	ahead, gap, found := leader(own, arrivals)
	if !found || gap <= abreastNM || gap > oppositeBaseNM || !opposite(ahead) {
		return contract.Track{}, false
	}
	return ahead, true
}

// stepped is how low an arrival may be brought: a thousand feet above where
// its approach is joined while another turns in ahead of it from the other
// side or while it waits for its base near one already down (waitsAbove), and the
// joining altitude itself otherwise or where it is already below the step. Then it is
// kept off the level of anybody else waiting near it (freeOfWaiting). It is never under
// groundFt, and what the ground raises it to is kept off them too.
func (m *Module) stepped(ctx context.Context, state State, input contract.Input, f final, joinFt, groundFt int) int {
	return m.freeOfWaiting(ctx, state, input, max(groundFt, m.steppedForFinal(ctx, state, input, f, joinFt)))
}

// steppedForFinal is that for the arrivals to this final alone.
func (m *Module) steppedForFinal(ctx context.Context, state State, input contract.Input, f final, joinFt int) int {
	above := joinFt + oppositeBaseFt
	if assigned, known := assignedLevel(state); (known && assigned < above) || input.World.Ownship.AltitudeFtMSL < float64(above) {
		return joinFt
	}
	if _, opposite := m.oppositeAhead(ctx, input, f); opposite {
		return above
	}
	if standing := input.World.Ownship.AltitudeFtMSL >= float64(above+partWayMarginFt) || assignedLevelIs(state, above); standing &&
		m.waitsAbove(ctx, state, input, f) {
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
// own altitude coming in ahead of it from the other side, or in too close to
// one on the final, turning onto it, or turned in toward it from this side, or that
// would lead into anybody at all in the next minute and a half (baseLeadsInto).
func (m *Module) baseWaits(ctx context.Context, state State, input contract.Input, f final) bool {
	ownship := input.World.Ownship
	outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if state.Emergency != nil || outbound >= interceptMaxNM {
		// An aircraft in distress waits for nobody, and a downwind is not
		// carried past where final can be joined.
		return false
	}
	if m.wouldBeTakenBack(ctx, state, input, f) {
		return true
	}
	if outbound >= lastBaseNM-2 {
		// The turn from here is flown to the last base.
		return false
	}
	if f.turnsInClose(m.gapFor(ctx, input, f)) || m.followsClose(ctx, input, f) {
		return true
	}
	if m.baseLeadsInto(ctx, state, input, f) {
		return true
	}
	leader, opposite := m.oppositeAhead(ctx, input, f)
	return opposite && math.Abs(leader.AltitudeFtMSL-ownship.AltitudeFtMSL) < oppositeBaseFt
}

// turnOnWaits reports a turn onto final that would bring this arrival in beside
// another: one on the final or turning onto it, or one ahead of it from the other
// side at its own altitude and as far to go. The second is asked however far beside
// the final the other still is, and however far out the two are, because a base may
// be given past the last base whoever is opposite (baseWaits).
func (m *Module) turnOnWaits(ctx context.Context, state State, input contract.Input, f final) bool {
	if _, _, crowded := f.gapAhead(m.gapFor(ctx, input, f)); crowded && !m.lastTurnBeforeFinal(ctx, state, input, f) {
		return true
	}
	if state.Emergency != nil {
		return false
	}
	if m.besideCleared(ctx, input, f) {
		return true
	}
	other, opposite := m.oppositeAhead(ctx, input, f)
	if !opposite || math.Abs(other.AltitudeFtMSL-input.World.Ownship.AltitudeFtMSL) >= oppositeBaseFt {
		return false
	}
	apart, _ := f.milesApart(input.World.Ownship, other)
	return apart < finalGapNM
}

// lastTurnBeforeFinal reports an arrival on its base that has to be turned on now or crosses
// its final, held only by arrivals that are neither cleared nor on that final themselves.
// Those can still be sent out again. One carried through its final comes to a parallel's,
// where nobody expects it. The one cleared is waited for all the same (besideCleared).
func (m *Module) lastTurnBeforeFinal(ctx context.Context, state State, input contract.Input, f final) bool {
	ownship := input.World.Ownship
	if m.landing == nil || state.Vectoring == nil || !state.Vectoring.Base || !f.throughFinal(ownship) {
		return false
	}
	gap := m.gapFor(ctx, input, f)
	ownOut, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return !slices.ContainsFunc(gap.World.Tracks, func(track contract.Track) bool {
		if !f.joinsWith(ownship, track, gap.landingHere[track.ID]) {
			return false
		}
		out, left := f.position(track.LatitudeDeg, track.LongitudeDeg)
		apart, counts := f.milesApart(ownship, track)
		if math.Abs(ownOut-out) >= finalGapNM && (!counts || apart >= finalGapNM) {
			return false
		}
		onFinal := math.Abs(left) <= onFinalLateralNM && math.Abs(angleBetween(track.GroundTrackDeg, f.trueCourse)) <= onFinalDeg
		return onFinal || track.FlightID == "" ||
			m.clearedForApproach(ctx, input, track.FlightID) && m.landingOn(ctx, input, track) == f.runway
	})
}

// An arrival that has missed its turn is turned again. The base is given once
// and a downwind is corrected a limited number of times, so an arrival those
// do not bring onto final needs new vectors: a new downwind, or a base from
// where it is.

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
	if !f.converging(ownship) && outbound < interceptMaxNM && math.Abs(left) <= interceptLateralNM {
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
	if vectoring == nil || state.Approach != nil || assigned == nil || circling(state, input) ||
		input.Since().Sub(assigned.At) < turningWindow {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	f, _, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn || ownship.GroundspeedKts <= 0 || f.leadsToFinal(ownship) {
		return contract.Outcome{}, false, nil
	}
	heading, base := f.wayBack(ownship)
	if !assigned.Orbit && assigned.HeadingDeg == f.assignedHeading(heading) {
		// It already has the right heading and is not flying it, which
		// offVectors handles. A circle is not a heading, and is not said again.
		return contract.Outcome{}, false, nil
	}
	outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, heading, vectorsAmended{Again: true, Base: base})
	return outcome, said, err
}

// wayBack is the heading that brings an arrival flying away back to the final, and
// whether it is a base.
func (f *final) wayBack(ownship contract.AircraftState) (heading float64, base bool) {
	outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	switch {
	case outbound > lastBaseNM:
		return f.windowHeading(ownship), true
	case f.pastDownwind(ownship):
		return f.baseHeading(ownship), true
	}
	return f.downwindHeading(ownship), false
}
