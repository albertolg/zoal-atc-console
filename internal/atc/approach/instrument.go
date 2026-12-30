package approach

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// instrument is a pilot asking for a published approach. Only an approach the
// field publishes is ever named; the procedures come from the same data as the
// pilot's charts.
func (m *Module) instrument(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	requested := judged.Slot("runway")
	wanted := contract.ApproachKind(strings.ToLower(strings.TrimSpace(judged.Slot("approach"))))
	field, issue := m.field(ctx, input)
	if issue != "" {
		rec.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: issue})
		return rec.speak(input, contract.CategoryAdvisory, standByWords(callsign))
	}
	// "Vectors for the visual" names no published procedure, because a visual
	// approach is not one. It is vectors to the visual (7-4-2), given in visual
	// conditions and refused with the weather when the field is not in them.
	visualAsked := wanted == "visual"
	letter, ident := letterSaid(judged.Slot("letter")), judged.Slot("ident")
	if judged.Slot("not_authorised") == "yes" {
		if playing, runway, found := m.inPlay(ctx, state, input); found && authorisationRequired(playing) {
			return m.offerInstead(ctx, rec, state, input, field, runway, "pilot_not_authorised")
		}
	}
	if visualAsked {
		wanted = ""
		if observation, known := m.observed(ctx, input); known && !visualConditions(observation) {
			rec.Add(eventApproachRefused, approachRefused{Runway: requested, Reason: "field_not_vfr"})
			return rec.speak(input, contract.CategoryAdvisory,
				unableVisualWords(callsign, fieldName(field), observation, field.Standard()))
		}
	}
	if requested == "" && wanted == "" && letter == "" && !visualAsked && state.Approach == nil && state.Vectoring == nil {
		// Nothing named: "which approach are we expecting?", or "request the
		// approach". This position gives the type of approach to expect
		// (4-7-10) and the field gives the runway in use, so the pilot is told
		// rather than asked "say landing runway".
		if expected, runway, expecting := m.expectedFor(ctx, state, input, state.Runway); expecting {
			if state.Requested == nil && m.brief(ctx, rec, state, input, field, runway) {
				return rec.speak(input, contract.CategoryAdvisory, expectVisualWords(callsign, runway))
			}
			return rec.speak(input, contract.CategoryAdvisory, expectApproachWords(callsign, expected, runway))
		}
	}
	runway := requested
	if runway == "" {
		runway = state.Runway
	}
	if runway == "" {
		// The runway in use is the one an arrival lands on unless it asked for
		// another, the same as for a pilot reporting the field.
		runway, _ = m.runwayInUse(ctx, input)
	}
	if runway == "" {
		return rec.speak(input, contract.CategoryAdvisory, sayRunwayWords(callsign))
	}
	var preface contract.Words
	if requested != "" {
		var refusal contract.Words
		preface, refusal = m.runwayRequest(ctx, input, field, requested)
		if refusal != nil && state.Emergency == nil {
			rec.Add(eventApproachRefused, approachRefused{Runway: requested, Reason: "opposite_direction_traffic"})
			return rec.speak(input, contract.CategoryAdvisory, refusal)
		}
	}

	published := field.Approaches(runway)
	if len(published) == 0 {
		rec.Add(eventApproachRefused, approachRefused{Runway: runway, Reason: "none_published"})
		return rec.speak(input, contract.CategoryAdvisory,
			noApproachWords(callsign, runway, fieldName(field)))
	}
	established := judged.Slot("established") == "yes"
	if established && wanted == contract.ApproachLocaliser {
		if _, published := pick(published, wanted); !published {
			// "Established localizer" is how pilots report the ILS's localizer.
			wanted = contract.ApproachILS
		}
	}
	chosen, found, named := pickNamed(published, wanted, letter, ident)
	agreed, standing := agreedApproach(state, published, runway)
	if wanted == "" && !named && standing {
		// No kind named, and an approach to this runway already agreed: that
		// one, not the default for a fresh request. A readback may carry the
		// runway without the kind.
		chosen, found = agreed, true
	}
	if !found {
		// Not published for this runway, so the pilot is told what is.
		rec.Add(eventApproachRefused, approachRefused{
			Runway: runway, Reason: "kind_not_published_" + string(wanted),
		})
		return rec.speak(input, contract.CategoryAdvisory,
			otherApproachWords(callsign, wanted, letter, published, runway))
	}
	if visualAsked {
		rec.Add(eventApproachBriefed, ApproachBriefed{Runway: runway})
	}
	if !visualAsked && (named && letterOf(chosen) != "" || wanted != "" && curvedFinal(chosen)) {
		asked := Requested{Runway: runway, Ident: chosen.Ident}
		rec.Add(eventApproachRequested, asked)
		state.Requested = &asked
	}
	if standing := state.Approach; standing != nil && standing.Ident == chosen.Ident {
		if standing.ReadBack || established {
			// Cleared, read back, and now saying the runway again: a report,
			// not a request. Repeating the clearance would repeat a heading the
			// aircraft has finished with.
			return m.establishedReport(ctx, rec, state, input)
		}
		return rec.instruct(input, contract.CategoryClearance, standing.Words(), standing.elements(),
			readbacks.Arm(standing.ID, input.Since()))
	}

	if state.sinceTerrainAlert(input.Since()) && state.Approach == nil && state.Emergency == nil {
		// Every approach goes down, and this aircraft was just told to climb or
		// to look at its altitude.
		return rec.speak(input, contract.CategoryAdvisory, contract.Prefaced(expectApproachWords(callsign, chosen, runway), preface))
	}
	if curvedFinal(chosen) {
		if visualAsked || (wanted == "" && !named && state.Requested == nil && m.visualExpected(ctx, state, input, field, runway)) {
			// To the runway's own centreline: the approach has none.
			state.Runway = runway
			if outcome, said, err := m.vectorsForVisual(ctx, rec, state, input, field); said || err != nil {
				return outcome, err
			}
			return rec.speak(input, contract.CategoryAdvisory, joined(" ", expectVisualWords(callsign, runway),
				reportFieldWords("", fieldName(field))))
		}
		return m.askedForPublished(ctx, rec, state, input, chosen, runway, established, preface)
	}
	if final, drawn := m.finalFor(ctx, input, runway, chosen); drawn && established && state.Approach == nil {
		// Reporting established on an approach nobody has cleared yet. Where
		// the radar agrees, the answer is the clearance; where it does not,
		// it is the vectors the aircraft would have been given anyway.
		if _, _, crowded := final.gapAhead(m.gapFor(ctx, input, final)); !crowded && final.established(input.World.Ownship) &&
			(state.Emergency != nil || !final.tooHighOnFinal(input.World.Ownship)) {
			return m.clearEstablished(rec, input, chosen, runway, preface)
		}
	}
	if final, drawn := m.finalFor(ctx, input, runway, chosen); drawn {
		if direct := judged.Slot("direct"); direct != "" && !visualAsked && state.Approach == nil {
			outcome, refused, cleared, err := m.askedDirect(ctx, rec, input, final, chosen, runway, direct, preface)
			if cleared || err != nil {
				return outcome, err
			}
			preface = refused
		}
		// Asked for vectors without naming an instrument approach, at a field
		// whose arrivals expect the visual: vectors for the visual (7-4-2). The
		// final is still drawn off the instrument approach, which a pilot who
		// never sees the field is cleared for instead. Saying "vectors ILS" to
		// a pilot told "expect visual" would change their approach without
		// saying so.
		visual := visualAsked
		if wanted == "" && !visualAsked {
			if standing {
				// Already vectoring: what the pilot was told then, rather than
				// what this runway's procedures happen to be.
				visual = state.Approach == nil && state.Vectoring != nil &&
					state.Vectoring.Ident == agreed.Ident && state.Vectoring.Visual
			} else {
				visual = m.brief(ctx, rec, state, input, field, runway)
			}
		}
		outcome, said, err := m.vectorToFinal(ctx, rec, state, input, final, chosen, runway, preface, visual)
		if said || err != nil {
			return outcome, err
		}
		// The ground allows no heading from here yet, and no fix is in reach:
		// what they asked for is what to expect, and it is looked at again with
		// every report.
		words := expectApproachWords(callsign, chosen, runway)
		if visual {
			words = joined(" ", expectVisualWords(callsign, runway), reportFieldWords("", fieldName(field)))
		}
		return rec.speak(input, contract.CategoryAdvisory, contract.Prefaced(words, preface))
	}

	clearance := Clearance{
		ID: input.TransmissionID(), Kind: string(chosen.Approach),
		Ident: chosen.Ident, Runway: runway,

		Phrase: contract.PhraseOf(instrumentApproachWords(callsign, chosen, runway))}
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, contract.Prefaced(clearance.Words(), preface), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// pick is the approach the pilot asked for. One who asked for a runway without
// saying which approach gets the ILS where the runway has one, because that is
// what a controller runs an arrival onto; the order the data lists procedures
// in means nothing.
//
// An approach with radius-to-fix legs is an RNP AR approach, flown only by
// crews and aircraft authorised for it, and is not chosen for a pilot while the
// runway has another. The one asked for by kind is still the one given.
func pick(published []contract.Procedure, wanted contract.ApproachKind) (contract.Procedure, bool) {
	var candidates []contract.Procedure
	for _, procedure := range published {
		if wanted == "" || procedure.Approach == wanted {
			candidates = append(candidates, procedure)
		}
	}
	if len(candidates) == 0 {
		return contract.Procedure{}, false
	}
	if wanted == "" {
		for _, procedure := range candidates {
			if procedure.Approach == contract.ApproachILS && !authorisationRequired(procedure) {
				return procedure, true
			}
		}
	}
	for _, procedure := range candidates {
		if !authorisationRequired(procedure) {
			return procedure, true
		}
	}
	// All of them need it: one with a straight final, which can be vectored to,
	// and where there is none of those either, the Zulu. The letter says
	// nothing about what an approach needs (AIM 5-4-5), but the Zulu is what
	// airlines mostly ask for.
	for _, procedure := range candidates {
		if !curvedFinal(procedure) {
			return procedure, true
		}
	}
	for _, procedure := range candidates {
		if letterOf(procedure) == contract.SpellOut("Z") {
			return procedure, true
		}
	}
	return candidates[0], true
}

// authorisationRequired is an approach with a radius-to-fix leg anywhere in
// it, which is what makes it RNP AR.
func authorisationRequired(procedure contract.Procedure) bool {
	for _, segment := range procedure.Segments {
		for _, leg := range segment.Legs {
			if leg.Path == "RF" {
				return true
			}
		}
	}
	return false
}

// expectedApproach is the approach this position will run an arrival onto: the
// runway it asked for or the one in use, and on it the ILS where there is one
// (pick). Nothing where no runway is known or the runway publishes nothing.
func (m *Module) expectedApproach(ctx context.Context, input contract.Input, runway string) (contract.Procedure, string, bool) {
	if runway == "" {
		inUse, known := m.runwayInUse(ctx, input)
		if !known {
			return contract.Procedure{}, "", false
		}
		runway = inUse
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Procedure{}, "", false
	}
	published := field.Approaches(runway)
	if len(published) == 0 {
		return contract.Procedure{}, "", false
	}
	chosen, found := pick(published, "")
	return chosen, runway, found
}

// acknowledgesExpectation is a "readback" that only repeats the runway this
// position told the aircraft to expect, with nothing outstanding to read back.
func acknowledgesExpectation(state State, judged judgement) bool {
	if state.Approach != nil || (state.Assigned != nil && !state.Assigned.ReadBack) || state.Runway == "" {
		return false
	}
	runway := judged.Slot("runway")
	if runway == "" || contract.NormalizeRunway(runway) != contract.NormalizeRunway(state.Runway) {
		return false
	}
	return judged.Slot("altitude_ft") == "" && judged.Slot("heading") == ""
}

// agreedApproach is the approach to a runway this position is already working
// the aircraft on: the one it cleared, or the one it is vectoring for.
func agreedApproach(state State, published []contract.Procedure, runway string) (contract.Procedure, bool) {
	ident := ""
	switch {
	case state.Approach != nil && state.Approach.Ident != "" &&
		contract.NormalizeRunway(state.Approach.Runway) == contract.NormalizeRunway(runway):
		ident = state.Approach.Ident
	case state.Vectoring != nil && state.Vectoring.Ident != "" &&
		contract.NormalizeRunway(state.Vectoring.Runway) == contract.NormalizeRunway(runway):
		ident = state.Vectoring.Ident
	default:
		return contract.Procedure{}, false
	}
	for _, procedure := range published {
		if procedure.Ident == ident {
			return procedure, true
		}
	}
	return contract.Procedure{}, false
}

// intendsRunway is an aircraft whose intentions this position already knows:
// a runway it is being vectored or cleared onto.
func intendsRunway(state State) bool {
	return state.Runway != "" && (state.Vectoring != nil || state.Approach != nil)
}

// clearEstablished clears an aircraft the radar shows already on final for the
// approach: no heading, because it is flying the one it needs.
func (m *Module) clearEstablished(rec *recorder, input contract.Input, procedure contract.Procedure, runway string, preface contract.Words) (contract.Outcome, error) {
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: string(procedure.Approach),
		Ident: procedure.Ident, Runway: runway, Curved: curvedFinal(procedure),

		Phrase: contract.PhraseOf(instrumentApproachWords(input.Flight.Callsign, procedure, runway))}
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, contract.Prefaced(clearance.Words(), preface), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// onClearedFinal is an aircraft established on the final of the instrument
// approach it is cleared for, anywhere along it. Without a drawn final it is
// taken to be, so the clearance it has stands.
func (m *Module) onClearedFinal(ctx context.Context, state State, input contract.Input) bool {
	if miles, on, curved := m.onCurvedApproach(ctx, state, input); curved {
		return on && miles <= towerHandoffNM
	}
	f, drawn := m.clearedFinal(ctx, state, input)
	if !drawn {
		return true
	}
	return f.aligned(input.World.Ownship)
}

// aligned is an aircraft on a final, anywhere along it.
func (f *final) aligned(ownship contract.AircraftState) bool {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return outbound > 0 && math.Abs(left) <= establishedNM &&
		math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) <= establishedDeg
}

// clearedFinal is the final approach course of the instrument approach this
// aircraft is cleared for, where the diagram draws its runway.
func (m *Module) clearedFinal(ctx context.Context, state State, input contract.Input) (final, bool) {
	cleared := state.Approach
	if cleared == nil || cleared.Ident == "" {
		return final{}, false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return final{}, false
	}
	for _, published := range field.Approaches(cleared.Runway) {
		if published.Ident == cleared.Ident {
			return m.finalFor(ctx, input, cleared.Runway, published)
		}
	}
	return final{}, false
}
