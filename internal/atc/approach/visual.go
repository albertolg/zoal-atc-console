package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// visual is the pilot reporting the airport in sight, which is one of the two
// things that make a visual approach clearance possible here; the arrival
// ahead in sight is the other (leaderInSight).
//
// 7-4-3 asks two questions and this answers both from published facts: the
// pilot has reported the field, and the weather there is VFR — or the pilot is
// told there is none, which the same paragraph allows in as many words.
//
// Where the report comes changes the answer (A63). Already cleared for the
// instrument approach and established on it, the clearance stands and the
// report is acknowledged: into Kennedy the answer to a field in sight after
// the ILS clearance would have been the whole ILS clearance again, to be read
// back again. Cleared for it and not yet on it, the visual replaces it, which
// is the approach a controller in visual conditions would rather run. And on
// vectors more than twenty miles out the report is kept and the visual is
// cleared once the aircraft is inside them (clearVisualWhenClose), because
// cleared there it would navigate itself through the rest of the sequence.
func (m *Module) visual(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	runway := judged.Slot("runway")
	if runway == "" {
		runway = state.Runway
	}
	if runway == "" {
		// The runway in use is the one an arrival lands on unless it asked for
		// another, so a pilot reporting the field is not asked which.
		runway, _ = m.runwayInUse(ctx, input)
	}
	rec.Add(eventFieldReported, fieldReported{Runway: runway})
	if runway == "" {
		return rec.speak(input, contract.CategoryAdvisory, sayRunwayWords(callsign))
	}
	if standing := state.Approach; standing != nil && standing.Runway == runway {
		if standing.Kind == "visual" || standing.Ident == "" {
			return rec.instruct(input, contract.CategoryClearance, standing.Words(), standing.elements(),
				readbacks.Arm(standing.ID, input.Since()))
		}
		if m.onClearedFinal(ctx, state, input) {
			return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
		}
		if !m.reportedVisual(ctx, input) {
			// A working ILS is not traded for a visual on weather that is
			// below VFR, or that nobody has reported.
			return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
		}
	}
	if state.Approach == nil && state.Vectoring != nil && m.beyondVisualRange(ctx, input) {
		return rec.speak(input, contract.CategoryAdvisory, rogerExpectVisualWords(callsign, runway))
	}
	if m.visualWaitsForVectors(ctx, state, input) {
		// The report is kept; the vectors carry on, and the visual is
		// cleared with the turn onto final (A82).
		return rec.speak(input, contract.CategoryAdvisory, rogerExpectVisualWords(callsign, runway))
	}
	if m.visualHeld(ctx, input, runway) {
		// The report is kept; the visual is cleared once the gap is there
		// (clearVisualWhenClose). An instrument approach already cleared
		// stands meanwhile (A79).
		if state.Approach != nil {
			return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
		}
		return rec.speak(input, contract.CategoryAdvisory, rogerExpectVisualWords(callsign, runway))
	}
	return m.clearVisual(ctx, rec, input, runway, "", false)
}

// clearVisual issues the visual approach to runway, behind the arrival of the
// type given where the pilot reported that in sight rather than the field.
func (m *Module) clearVisual(ctx context.Context, rec *recorder, input contract.Input, runway, following string, wake bool) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	field, issue := m.field(ctx, input)
	if issue != "" {
		rec.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: issue})
	}
	observation, known := m.observed(ctx, input)
	if known && !visualConditions(observation) {
		rec.Add(eventApproachRefused, approachRefused{Runway: runway, Reason: "field_not_vfr"})
		return rec.speak(input, contract.CategoryAdvisory,
			unableVisualWords(callsign, fieldName(field), observation, field.Standard()))
	}

	clearance := Clearance{
		ID: input.TransmissionID(), Kind: "visual", Runway: runway, At: input.Since(), Following: following,
	}
	if following != "" {
		clearance.Phrase = contract.PhraseOf(followVisualWords(callsign, following, runway, known, wake))
	} else {
		clearance.Phrase = contract.PhraseOf(visualApproachWords(callsign, runway, known))
	}
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// beyondVisualRange is an arrival further from the field than the field is
// pointed out from.
func (m *Module) beyondVisualRange(ctx context.Context, input contract.Input) bool {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if !ownshipPosition.Usable() ||
		!fieldPosition.Usable() {
		return false
	}
	return fieldPosition.DistanceNM(ownship.Position()) > pointOutNM
}

// leaderInSight is the pilot reporting the arrival ahead in sight, the one this
// position called as the traffic to follow (FAA JO 7110.65 7-4-3 b): "follow
// the A320, cleared visual approach runway three one left". It is how a busy
// field fills its visual approaches, because the arrival ahead is in front of
// the pilot long before the runway is (A63). Traffic in sight with nothing
// called to follow is only acknowledged.
func (m *Module) leaderInSight(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	vectoring := state.Vectoring
	if state.Approach != nil || vectoring == nil || vectoring.LeaderID == "" {
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	var leader contract.Track
	for _, track := range input.World.Tracks {
		if track.ID == vectoring.LeaderID {
			leader = track
		}
	}
	if leader.ID == "" || leader.OnGround {
		// Landed or gone from the picture: there is nothing to follow.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	rec.Add(eventLeaderReported, leaderReported{TrackID: leader.ID})
	following := strings.TrimSpace(leader.AircraftType)
	if following == "" {
		following = vectoring.LeaderType
	}
	return m.clearVisual(ctx, rec, input, vectoring.Runway, following, m.wakeCaution(ctx, input, leader))
}

// wakeCaution is an arrival following a heavy or a super, which is told
// "caution wake turbulence" with the clearance (FAA JO 7110.65 2-1-20, 7-4-1).
func (m *Module) wakeCaution(ctx context.Context, input contract.Input, leader contract.Track) bool {
	if m.wake == nil || strings.TrimSpace(leader.AircraftType) == "" {
		return false
	}
	ahead, known := m.wake.WakeCategory(ctx, strings.TrimSpace(leader.AircraftType))
	if !known || (ahead != contract.WakeHeavy && ahead != contract.WakeSuper) {
		return false
	}
	if own, known := m.wake.WakeCategory(ctx, strings.TrimSpace(input.World.Ownship.AircraftType)); known && own == contract.WakeSuper {
		return false
	}
	return true
}

// reportedVisual is the field's own fresh report saying VFR. Clearing a pilot
// who has asked is allowed on no report at all, with "weather not available";
// this position offering a visual on its own initiative is not (A63).
func (m *Module) reportedVisual(ctx context.Context, input contract.Input) bool {
	observation, known := m.observed(ctx, input)
	return known && visualConditions(observation)
}

// visualConditions is what 7-4-3 requires of the field: VFR, which is a ceiling
// at or above a thousand feet and three miles of visibility. A report that says
// nothing about visibility does not say the field is VFR.
func visualConditions(observation contract.Observation) bool {
	if ceiling := observation.CeilingFtAGL(); ceiling > 0 && ceiling < visualCeilingFt {
		return false
	}
	if observation.CAVOK {
		return true
	}
	return observation.VisibilityMeters >= visualVisibilityMeters
}

// observed is the field's own report, when it is fresh enough to be the weather
// there rather than the weather an hour ago.
func (m *Module) observed(ctx context.Context, input contract.Input) (contract.Observation, bool) {
	return contract.FreshObservation(ctx, m.weather, input, staleObservation)
}

// visualFinal is the runway's own final for a visual approach, which is
// published nowhere: the extended centreline of the runway it was cleared to.
func (m *Module) visualFinal(ctx context.Context, state State, input contract.Input) (final, bool) {
	cleared := state.Approach
	if cleared == nil || cleared.Ident != "" || cleared.Runway == "" {
		return final{}, false
	}
	return m.finalFor(ctx, input, cleared.Runway, contract.Procedure{})
}
