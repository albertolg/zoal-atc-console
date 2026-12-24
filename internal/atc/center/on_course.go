package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// onCourse is a pilot reporting they are back on their route, or proceeding
// direct to the fix this position told them to go to when able.
//
// Out of Jakarta AC21 deviated around weather, was told "when able proceed
// direct PKP", and reported "direct to Papa Kilo Papa". With no act for that
// it was stood by, and a minute later told "unable, Center has no information
// on that" (C71). It is a report, and asks for nothing: the answer is a roger.
// A fix other than the one this position named is a pilot asking for that
// one, and is answered the way any request for direct is.
func (m *Module) onCourse(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	reported := strings.ToUpper(strings.TrimSpace(judged.Slot("fix")))
	if reported != "" && !strings.EqualFold(reported, state.Direct) {
		return m.direct(ctx, rec, state, input, judged)
	}
	if state.Deviating {
		rec.Add(eventDeviationEnded, struct{}{})
	}
	return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
}
