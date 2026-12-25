package oceanic

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Oceanic tells a pilot to do instead of "unable" alone.
//
// When a request matches nothing this position holds, the model is asked which
// of its next steps fits, given the aircraft's state, its plan and the last
// exchanges. Oceanic then says its own sentence for that step. With no radar
// there is no traffic or vector to offer.

// The next steps Oceanic can name, as keys.
const (
	insteadReport = "send_position_report"
	insteadLevel  = "request_level"
	insteadNobody = answer.Nobody
)

// options is what Oceanic can tell this pilot to do.
func (m *Module) options() []answer.Option {
	return []answer.Option{
		{Key: insteadReport, Detail: "this position works from position reports: position, time, level and the next fix with its estimate"},
		{Key: insteadLevel, Detail: "the pilot can ask this position for a different level"},
		{Key: insteadNobody, Detail: "nothing at this console covers the request, and no other position has it either"},
	}
}

// instead is Oceanic's sentence for the step chosen, or "" for none.
func (m *Module) instead(key string) contract.Words {
	switch key {
	case insteadReport:
		return line("instead_report")
	case insteadLevel:
		return line("instead_level")
	default:
		return nil
	}
}

// heldElsewhere is the reply to a request Oceanic holds nothing for: the next
// step, or the plain "unable" sentence when none fits.
func (m *Module) heldElsewhere(ctx context.Context, _ State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) answer.Reply {

	key := questions.Explain(ctx, m.model, m.options(), situation,
		input, asked, reason, stateVersion)
	return questions.Directed(replied, input, reason, key, m.instead(key), notMyFactWords(input.Flight.Callsign))
}
