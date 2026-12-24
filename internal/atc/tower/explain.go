package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Tower tells a pilot to do instead of "unable" alone.
//
// When the answer places a request on nothing this position holds, Tower asks
// which of its next steps fits — with the aircraft's state, its plan and the
// last exchanges in front of the model — and says its own sentence for the one
// chosen. Every frequency in it is the published one, looked up here; none of
// it authorizes anything. A runway is never given by this path: the steps only
// tell the pilot which report or which position gets them one.

// The next steps Tower can name, as keys.
const (
	insteadGround    = "ground_handles_it"
	insteadDeparture = "departure_handles_it"
	insteadReady     = "report_ready_for_departure"
	insteadInbound   = "report_position_inbound"
	insteadNobody    = answer.Nobody
)

// options is what Tower can tell this pilot to do, now.
func (m *Module) options(ctx context.Context, input contract.Input) []answer.Option {
	var options []answer.Option
	if m.otherChannel(ctx, input, contract.RoleGround) {
		options = append(options, answer.Option{Key: insteadGround,
			Detail: "taxi, pushback, gates and moving on the airport off the runways are Ground's"})
	}
	if m.otherChannel(ctx, input, contract.RoleDeparture) {
		options = append(options, answer.Option{Key: insteadDeparture,
			Detail: "climbs, headings and routing after takeoff are Departure's"})
	}
	if input.World.Ownship.OnGround {
		options = append(options, answer.Option{Key: insteadReady,
			Detail: "a departure is given the runway when it reports ready at the holding point"})
	} else {
		options = append(options, answer.Option{Key: insteadInbound,
			Detail: "an arrival is sequenced and cleared once it reports its position inbound"})
	}
	return append(options, answer.Option{Key: insteadNobody,
		Detail: "nothing at this console covers the request, and no other position has it either"})
}

// otherChannel reports whether a role is somebody else on another channel.
func (m *Module) otherChannel(ctx context.Context, input contract.Input, role contract.Role) bool {
	channel, _ := m.channelFor(ctx, input, role)
	return channel == 0 || channel != input.Station.FrequencyHz
}

// instead is Tower's sentence for the step chosen, or "" for none.
func (m *Module) instead(ctx context.Context, input contract.Input, key string) contract.Words {
	switch key {
	case insteadGround:
		return m.elsewhereOn(ctx, input, "position_ground", contract.RoleGround)
	case insteadDeparture:
		return m.elsewhereOn(ctx, input, "position_departure", contract.RoleDeparture)
	case insteadReady:
		return line("instead_ready")
	case insteadInbound:
		return line("instead_inbound")
	default:
		return nil
	}
}

func (m *Module) elsewhereOn(ctx context.Context, input contract.Input, owner string, role contract.Role) contract.Words {
	if channel, _ := m.channelFor(ctx, input, role); channel != 0 {
		return line("instead_owner_on", "position", line(owner), "name", contract.Lowercased(line(owner)),
			"frequency", frequency(channel, m.standard(ctx, input)))
	}
	return line("instead_owner", "position", line(owner))
}

// heldElsewhere is the reply to a request Tower holds nothing for: the next
// step, or the sentence it always said.
func (m *Module) heldElsewhere(ctx context.Context, _ State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) answer.Reply {

	key := questions.Explain(ctx, m.model, m.options(ctx, input), situation,
		input, asked, reason, stateVersion)
	return questions.Directed(replied, input, reason, key, m.instead(ctx, input, key), notMyFactWords(input.Flight.Callsign))
}
