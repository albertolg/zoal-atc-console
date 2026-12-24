package approach

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The visual approach, flown to the end (A61).
//
// Into Minneapolis two things went wrong with it. Vectored for the visual and
// never reporting the field, the pilot heard "vector for visual approach
// runway one seven" and then, with nothing between, "cleared localizer runway
// one seven approach". And reporting the field on the next flight, the visual
// clearance never reached the cockpit at all: this position waited for its
// readback until the aircraft had landed, and never handed it to Tower.
//
// FAA JO 7110.65 has the controller help the pilot find the field — its clock
// position and distance, "report it in sight" (7-4-3) — and say so when the
// approach to expect changes (4-7-10). A clearance is issued when the pilot
// has it, so one that was never played is owed to them again.

const (
	// pointOutNM is where a field not yet reported is given by clock and
	// distance: close enough to be seen in visual conditions, and far enough
	// out to leave the base and the turn-on for the visual.
	pointOutNM = 20
	// maxResaid bounds a visual clearance said again for not reaching the
	// cockpit, so a radio that never plays cannot hold the frequency.
	maxResaid = 2
	// expectAfter is how long after the field was pointed out an arrival
	// already on its base, which has no base turn left to say it with, is
	// told to expect the instrument approach instead.
	expectAfter = 30 * time.Second
	// expectGiveUp is how long after the field, or the traffic to follow,
	// was pointed out an arrival still reporting neither is told to expect
	// the instrument approach on its own, wherever it is (A63). Into Kennedy
	// the field was pointed out at 19:39 and the ILS was first mentioned at
	// 19:53, in the same breath as the clearance for it.
	expectGiveUp = 3 * time.Minute
	// leaderCallNM is how close the arrival ahead must be to be called as the
	// traffic to follow: near enough to pick out in visual conditions.
	leaderCallNM = 12.0
	// unheardAfter is how long a clearance can go without the cockpit saying
	// anything about it before it is taken to have never played. Generous:
	// the voice and a queue behind other transmissions take seconds, not a
	// minute.
	unheardAfter = 60 * time.Second
)

// pointOutField gives the field by clock and distance to an arrival on
// vectors for the visual that has not reported it, once.
//
// An arrival whose vectors began on a base has no base turn left to carry the
// change of approach, so it is told on its own, half a minute after the field
// was pointed out and before the turn onto final.
func (m *Module) pointOutField(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring := state.Vectoring
	if vectoring == nil || !vectoring.Visual || state.FieldInSight ||
		state.Approach != nil || state.HandedTo != "" {
		return contract.Outcome{}, false, nil
	}
	// The weather the vectors for the visual began in is not the weather now.
	// A field that has gone below VFR is the instrument approach to expect,
	// said at once rather than after a point-out the visual would follow
	// into a refusal (FAA JO 7110.65 4-7-10, 7-4-3; A64).
	if !vectoring.InstrumentExpected {
		if observation, known := m.observed(ctx, input); known && !visualConditions(observation) {
			procedure, found := m.vectoredProcedure(ctx, input, *vectoring)
			if !found {
				return contract.Outcome{}, false, nil
			}
			rec.Add(eventVectorsAmended, vectorsAmended{Expected: true})
			outcome, err := rec.speak(input, contract.CategoryAdvisory,
				address(input.Flight.Callsign, then(expectInsteadWords(procedure, vectoring.Runway), ".")))
			return outcome, true, err
		}
	}
	if vectoring.PointedOut {
		if vectoring.InstrumentExpected || vectoring.PointedOutAt.IsZero() {
			return contract.Outcome{}, false, nil
		}
		asked := vectoring.PointedOutAt
		if vectoring.LeaderCalledAt.After(asked) {
			asked = vectoring.LeaderCalledAt
		}
		waited := input.Since().Sub(asked)
		procedure, found := m.vectoredProcedure(ctx, input, *vectoring)
		if !found {
			return contract.Outcome{}, false, nil
		}
		// No base turn left to carry it: already on the base, or headed in
		// toward final without one (A63). Otherwise it waits for the base,
		// or for long enough that the pilot is not going to see the field.
		noBase := vectoring.Base
		if f, drawn := m.finalFor(ctx, input, vectoring.Runway, procedure); drawn && f.converging(input.World.Ownship) {
			noBase = true
		}
		if !(noBase && waited >= expectAfter) && waited < expectGiveUp {
			return contract.Outcome{}, false, nil
		}
		rec.Add(eventVectorsAmended, vectorsAmended{Expected: true})
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			address(input.Flight.Callsign, then(expectInsteadWords(procedure, vectoring.Runway), ".")))
		return outcome, true, err
	}
	// The field is pointed out only on a fresh report saying VFR: a report
	// gone stale says nothing about whether the visual it asks for is there.
	if vectoring.InstrumentExpected || !m.reportedVisual(ctx, input) {
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if !ownshipPosition.Usable() ||
		!fieldPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	where := see(ownship, field.LatitudeDeg, field.LongitudeDeg)
	if where.DistanceNM > pointOutNM {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventVectorsAmended, vectorsAmended{PointedOut: true, At: input.Since()})
	outcome, err := rec.speak(input, contract.CategoryAdvisory,
		fieldPositionWords(input.Flight.Callsign, fieldName(field), where))
	return outcome, true, err
}

// pointOutLeader calls the arrival ahead on the same final as the traffic to
// follow, to an arrival on vectors for the visual that has not reported the
// field, once: "traffic to follow, eleven o'clock, six miles, two thousand
// five hundred, A320, report it in sight" (FAA JO 7110.65 7-4-3 b). Into
// Kennedy the only way to a visual was the pilot finding the runway; a pilot
// in a busy sequence sees the aircraft ahead first (A63).
func (m *Module) pointOutLeader(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring := state.Vectoring
	if vectoring == nil || !vectoring.Visual || !vectoring.PointedOut || vectoring.LeaderID != "" ||
		state.FieldInSight || state.Approach != nil ||
		state.HandedTo != "" {
		return contract.Outcome{}, false, nil
	}
	if !m.reportedVisual(ctx, input) {
		// No traffic to follow is offered into weather that would refuse
		// the visual it leads to.
		return contract.Outcome{}, false, nil
	}
	f, _, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	leader, _, found := m.sequenceLeader(ctx, input, f)
	if !found || leader.OnGround {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	where := see(ownship, leader.LatitudeDeg, leader.LongitudeDeg)
	if where.DistanceNM > leaderCallNM {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventVectorsAmended, vectorsAmended{
		Leader: leader.ID, LeaderType: strings.TrimSpace(leader.AircraftType), At: input.Since(),
	})
	outcome, err := rec.speak(input, contract.CategoryAdvisory, leaderWords(input.Flight.Callsign, where, leader))
	return outcome, true, err
}

// clearVisualWhenClose clears the visual approach for a field the pilot
// reported in sight while still too far out to be cleared to it, once the
// aircraft is inside the distance the field is pointed out from (A63).
func (m *Module) clearVisualWhenClose(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	// Off vectors too: a report held for the gap to the arrival ahead is
	// cleared when the gap is there, wherever the aircraft is flying (A79).
	if !state.FieldInSight || state.Approach != nil || state.Withdrawn != nil ||
		state.HandedTo != "" || m.beyondVisualRange(ctx, input) {
		return contract.Outcome{}, false, nil
	}
	if _, issue := m.field(ctx, input); issue != "" {
		return contract.Outcome{}, false, nil
	}
	if !m.reportedVisual(ctx, input) {
		// The weather went down since the report, or there is none: the
		// vectors carry on to the instrument approach. Refused here, the
		// refusal would be said again on every tick.
		return contract.Outcome{}, false, nil
	}
	runway := state.Runway
	if state.Vectoring != nil && state.Vectoring.Runway != "" {
		runway = state.Vectoring.Runway
	}
	if runway == "" || m.visualHeld(ctx, input, runway) || m.visualWaitsForVectors(ctx, state, input) {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.clearVisual(ctx, rec, input, runway, "", false)
	return outcome, true, err
}

// vectoredProcedure is the published approach the vectors are drawn on.
func (m *Module) vectoredProcedure(ctx context.Context, input contract.Input, vectoring Vectoring) (contract.Procedure, bool) {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Procedure{}, false
	}
	for _, published := range field.Approaches(vectoring.Runway) {
		if published.Ident == vectoring.Ident {
			return published, true
		}
	}
	return contract.Procedure{}, false
}

// resayVisual says a visual approach clearance again that never reached the
// cockpit. The pilot's report of the field still stands, so the clearance is
// still theirs; they have simply not heard it.
func (m *Module) resayVisual(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	withdrawn := state.Withdrawn
	if withdrawn == nil || state.Approach != nil || !state.FieldInSight || state.Resaid >= maxResaid ||
		!input.OnFrequency() {
		return contract.Outcome{}, false, nil
	}
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: withdrawn.Kind, Ident: withdrawn.Ident,
		Runway: withdrawn.Runway, SpeedKts: withdrawn.SpeedKts, Phrase: withdrawn.Phrase,
		At: input.Since(),
	}
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance, Again: true})
	outcome, err := rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
	return outcome, true, err
}

// unheard is a clearance the cockpit has said nothing about long after it was
// decided. One from before clearances kept their time is never taken to be.
func unheard(clearance Clearance, now time.Time) bool {
	return !clearance.At.IsZero() && now.Sub(clearance.At) > unheardAfter
}

// fieldPositionWords is the field where the pilot should look for it (FAA JO
// 7110.65 7-4-3): "Minneapolis Saint Paul Intl, twelve o'clock, one two miles,
// report it in sight."
func fieldPositionWords(callsign, field string, where relative) contract.Words {
	return address(callsign, line("field_position", "place", field,
		"clock", clockWords(where.Clock),
		"distance", spokenMiles(where.DistanceNM)))
}

// expectInsteadWords is the instrument approach an arrival vectored for the
// visual is to expect now, said ahead of an instruction: "expect localizer
// runway one seven approach".
func expectInsteadWords(procedure contract.Procedure, runway string) contract.Words {
	return line("expect_approach", "approach", approachRunway(approachName(procedure), runway))
}

// The gap before a visual approach.
//
// Cleared for the visual on the field alone, a pilot flies to the runway the
// shortest way, and the controller keeps the separation from the arrival
// ahead: the pilot was given no traffic to follow (FAA JO 7110.65 7-4-3 c,
// 7-4-4). Into San Diego on 30 November SWA352 and UAL1940 were cleared for
// the visual to 27 seconds apart, each on reporting the field, with the
// other a mile away and 700 feet below; they flew the final side by side,
// and Tower sent one or the other round five times in twenty minutes. Every
// missed approach was followed within a minute by the next visual, because
// the field reported for the approach that was over still stood (A79).
//
// So a visual is not cleared to an aircraft whose straight line to the
// threshold would put it within finalGapNM of another arrival on the
// runway's sequence, or of one on or turning onto its final, nor to one that
// is inside departingNM of the threshold and not on the final: climbing out
// over the field from a missed approach. The vectors carry on, and
// clearVisualWhenClose clears it once the gap is there.

// visualHeld is a visual approach to runway that cannot be cleared now for
// the arrivals around the aircraft, or for where the aircraft is.
func (m *Module) visualHeld(ctx context.Context, input contract.Input, runway string) bool {
	procedure, runway, expecting := m.expectedApproach(ctx, input, runway)
	if !expecting {
		return false
	}
	if curvedFinal(procedure) {
		procedure = contract.Procedure{}
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	if !drawn {
		return false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return false
	}
	point := geo.At(f.thresholdLat, f.thresholdLon)
	direct := point.DistanceNM(ownship.Position())
	if direct < departingNM {
		// Close to the field and not on its final: climbing out of a
		// missed approach, never joining from here.
		out, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
		course := ownship.HeadingDeg
		if ownship.GroundTrackKnown {
			course = ownship.GroundTrackDeg
		}
		if out <= 0 || math.Abs(left) > onFinalLateralNM || math.Abs(angleBetween(course, f.trueCourse)) > onFinalDeg {
			return true
		}
	}
	if _, _, gapAheadClose := f.gapAhead(input); gapAheadClose {
		return true
	}
	for _, track := range input.World.Tracks {
		if !f.arriving(track) {
			continue
		}
		state := trackState(track)
		if math.Abs(f.flyingMiles(state, f.leastGate(state))-direct) < finalGapNM {
			return true
		}
	}
	return false
}
