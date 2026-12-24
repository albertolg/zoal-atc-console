package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Departure tells a pilot to do instead of "unable" alone.
//
// When the answer places a request on nothing this position holds, Departure
// asks which of its next steps fits — with the aircraft's state, its plan and
// the last exchanges in front of the model — and says its own sentence for the
// one chosen. None of it authorizes anything: the steps name the request the
// pilot can make, which this position then decides on its own policy.

// The next steps Departure can name, as keys.
const (
	insteadAltitude = "request_altitude"
	insteadVector   = "request_heading_or_direct"
	insteadNext     = "next_controller_has_it"
	insteadNobody   = answer.Nobody
)

// options is what Departure can tell this pilot to do.
func (m *Module) options() []answer.Option {
	return []answer.Option{
		{Key: insteadAltitude, Detail: "the pilot can ask this position for a different altitude"},
		{Key: insteadVector, Detail: "the pilot can ask this position for a heading or to proceed direct to a fix"},
		{Key: insteadNext, Detail: "en-route matters, the destination's arrival and approach, are for the controller after handoff"},
		{Key: insteadNobody, Detail: "nothing at this console covers the request, and no other position has it either"},
	}
}

// instead is Departure's sentence for the step chosen, or "" for none.
func (m *Module) instead(key string) contract.Words {
	switch key {
	case insteadAltitude:
		return line("instead_altitude")
	case insteadVector:
		return line("instead_heading")
	case insteadNext:
		return line("instead_next")
	default:
		return nil
	}
}

// heldElsewhere is the reply to a request Departure holds nothing for: the
// next step, or the sentence it always said.
func (m *Module) heldElsewhere(ctx context.Context, _ State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) answer.Reply {

	key := questions.Explain(ctx, m.model, m.options(), situation,
		input, asked, reason, stateVersion)
	return questions.Directed(replied, input, reason, key, m.instead(key), notMyFactWords(input.Flight.Callsign))
}
