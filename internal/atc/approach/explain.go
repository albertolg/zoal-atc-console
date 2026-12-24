package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Approach tells a pilot to do instead of "unable" alone.
//
// When the answer places a request on nothing this position holds, Approach
// asks which of its next steps fits — with the aircraft's state, its plan and
// the last exchanges in front of the model — and says its own sentence for the
// one chosen. Every frequency in it is the published one, looked up here; none
// of it authorizes anything.

// The next steps Approach can name, as keys.
const (
	insteadTower    = "tower_handles_it"
	insteadApproach = "request_approach"
	insteadDescent  = "request_descent"
	insteadNobody   = answer.Nobody
)

// options is what Approach can tell this pilot to do, now.
func (m *Module) options(ctx context.Context, input contract.Input) []answer.Option {
	var options []answer.Option
	if m.otherChannel(ctx, input, contract.RoleTower) {
		options = append(options, answer.Option{Key: insteadTower,
			Detail: "the landing clearance, the runway once on final, and taxi after landing are Tower's"})
	}
	options = append(options,
		answer.Option{Key: insteadApproach,
			Detail: "the pilot can ask this position for a named approach or a visual approach"},
		answer.Option{Key: insteadDescent,
			Detail: "the pilot can ask this position for a lower altitude"},
		answer.Option{Key: insteadNobody,
			Detail: "nothing at this console covers the request, and no other position has it either"})
	return options
}

// otherChannel reports whether a role is somebody else on another channel.
func (m *Module) otherChannel(ctx context.Context, input contract.Input, role contract.Role) bool {
	channel, _ := m.channelFor(ctx, input, role)
	return channel == 0 || channel != input.Station.FrequencyHz
}

// instead is Approach's sentence for the step chosen, or "" for none.
func (m *Module) instead(ctx context.Context, input contract.Input, key string) contract.Words {
	switch key {
	case insteadTower:
		channel, _ := m.channelFor(ctx, input, contract.RoleTower)
		if channel == 0 {
			return line("instead_tower")
		}
		return line("instead_tower_on", "frequency", frequency(channel, m.standard(ctx, input)))
	case insteadApproach:
		return line("instead_approach")
	case insteadDescent:
		return line("instead_altitude")
	default:
		return nil
	}
}

// heldElsewhere is the reply to a request Approach holds nothing for: the
// next step, or the sentence it always said.
func (m *Module) heldElsewhere(ctx context.Context, _ State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) answer.Reply {

	key := questions.Explain(ctx, m.model, m.options(ctx, input), situation,
		input, asked, reason, stateVersion)
	return questions.Directed(replied, input, reason, key, m.instead(ctx, input, key), notMyFactWords(input.Flight.Callsign))
}
