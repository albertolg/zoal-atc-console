package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// followRunwayChange moves an arrival onto the field's new runway in use, when
// it changes before the arrival is cleared for an approach. The pilot is told
// what to expect now and the vectors to the old final end; the next report
// starts them to the new one from wherever the aircraft is.
//
// An arrival already cleared, or handed to Tower, keeps its runway, because
// the change is Tower's to sequence by then. So does one whose pilot asked for
// the runway.
func (m *Module) followRunwayChange(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Approach != nil || state.Withdrawn != nil || state.Emergency != nil || awaitingReadback(state) {
		return contract.Outcome{}, false, nil
	}
	if state.FieldRunway == "" || !sameRunway(state.Runway, state.FieldRunway) {
		return contract.Outcome{}, false, nil
	}
	now, known := m.runwayInUse(ctx, input)
	if !known || sameRunway(now, state.FieldRunway) {
		return contract.Outcome{}, false, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Outcome{}, false, nil
	}
	// Said the way the check-in said what to expect (4-7-10).
	var expect contract.Words
	if state.Requested == nil && m.brief(ctx, rec, state, input, field, now) {
		expect = expectVisualWords("", now)
	} else if procedure, runway, expecting := m.expectedFor(ctx, state, input, now); expecting {
		expect = expectApproachWords("", procedure, runway)
	} else {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventRunwayChanged, runwayChanged{From: state.Runway, Runway: now})
	outcome, err := rec.speak(input, contract.CategoryAdvisory, runwayChangeWords(input.Flight.Callsign, expect))
	return outcome, true, err
}

// sameRunway is two names for one runway end.
func sameRunway(left, right string) bool {
	normalized := contract.NormalizeRunway(left)
	return normalized != "" && normalized == contract.NormalizeRunway(right)
}
