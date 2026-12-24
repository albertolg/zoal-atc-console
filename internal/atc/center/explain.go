package center

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Center tells a pilot to do instead of "unable" alone.
//
// When the answer places a request on nothing this position holds, Center
// asks which of its next steps fits — with the aircraft's state, its plan and
// the last exchanges in front of the model — and says its own sentence for the
// one chosen. None of it authorizes anything: the steps name the request the
// pilot can make, which this position then decides on its own policy.

// The next steps Center can name, as keys.
const (
	insteadLevel     = "request_level"
	insteadDirect    = "request_direct"
	insteadDeviation = "request_weather_deviation"
	insteadApproach  = "approach_handles_it"
	insteadATIS      = "destination_atis"
	insteadNobody    = answer.Nobody
)

// options is what Center can tell this pilot to do.
func (m *Module) options(ctx context.Context, input contract.Input) []answer.Option {
	options := []answer.Option{
		{Key: insteadLevel, Detail: "the pilot can ask this position for a different level"},
		{Key: insteadDirect, Detail: "the pilot can ask this position to proceed direct to a fix"},
		{Key: insteadDeviation, Detail: "the pilot can ask this position to deviate left or right of course for weather"},
		{Key: insteadApproach, Detail: "the approach, the landing runway and arrival sequencing are Approach's, after handoff"},
	}
	if field, _, published := m.destinationATIS(ctx, input); published {
		// Only the destination's weather. "Weather and runway" took a question
		// about Boston's runway length on a flight to Miami, and the pilot was
		// told Center had no weather for Miami.
		options = append(options, answer.Option{Key: insteadATIS, Detail: "only when the pilot asked about the weather at " +
			field + ", their destination: its ATIS broadcasts it. Never for another airport, a runway, or anything else"})
	}
	// The open tier, offered only while an operator has it switched on: off,
	// the explanation is asked exactly as it was before the tier existed.
	if m.openEnabled(ctx) {
		options = append(options, answer.LookItUpOption())
	}
	return append(options, answer.Option{Key: insteadNobody,
		Detail: "nothing at this console covers the request, and no other position has it either"})
}

// instead is Center's sentence for the step chosen, or "" for none.
func (m *Module) instead(ctx context.Context, input contract.Input, key string) contract.Words {
	switch key {
	case insteadATIS:
		field, broadcast, published := m.destinationATIS(ctx, input)
		if !published {
			return nil
		}
		return line("instead_atis", "place", m.fieldWords(ctx, field),
			"frequency", frequency(broadcast.FrequencyHz, input.Station.Standard()))
	case insteadLevel:
		return line("instead_level")
	case insteadDirect:
		return line("instead_direct")
	case insteadDeviation:
		return line("instead_deviation")
	case insteadApproach:
		return line("instead_approach")
	default:
		return nil
	}
}

// heldElsewhere is the reply to a request Center holds nothing for: the next
// step, or the sentence it always said.
func (m *Module) heldElsewhere(ctx context.Context, state State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) (answer.Reply, *outgoing) {

	key := questions.Explain(ctx, m.model, m.options(ctx, input), situation,
		input, asked, reason, stateVersion)
	if key == answer.LookItUp && m.openEnabled(ctx) {
		return m.lookedItUp(ctx, state, input, asked, situation, reason, stateVersion)
	}
	return questions.Directed(replied, input, reason, key, m.instead(ctx, input, key), notMyFactWords(input.Flight.Callsign)), nil
}
