package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Delivery tells a pilot to do instead of "unable" alone.
//
// When the answer places a request on nothing this position holds, Delivery
// asks which of its next steps fits — with the aircraft's state, its plan and
// the last exchanges in front of the model — and says its own sentence for the
// one chosen. Every frequency in it is the published one, looked up here; none
// of it authorizes anything.

// The next steps Delivery can name, as keys.
const (
	insteadGround    = "ground_handles_it"
	insteadTower     = "tower_handles_it"
	insteadClearance = "request_ifr_clearance"
	insteadVFR       = "request_vfr_departure"
	insteadNobody    = answer.Nobody
)

// options is what Delivery can tell this pilot to do, now.
func (m *Module) options(ctx context.Context, state State, input contract.Input) []answer.Option {
	var options []answer.Option
	if m.otherChannel(ctx, input, contract.RoleGround) {
		options = append(options, answer.Option{Key: insteadGround,
			Detail: "pushback, start-up, taxi and anything about moving on the airport are Ground's"})
	}
	if m.otherChannel(ctx, input, contract.RoleTower) {
		options = append(options, answer.Option{Key: insteadTower,
			Detail: "takeoff, landing and anything about using a runway are Tower's"})
	}
	if state.Clearance == nil {
		options = append(options,
			answer.Option{Key: insteadClearance,
				Detail: "no clearance has been issued; an IFR flight should ask for its IFR clearance to its destination"},
			answer.Option{Key: insteadVFR,
				Detail: "no clearance has been issued; a VFR flight should say its direction of flight and requested altitude"})
	}
	return append(options, answer.Option{Key: insteadNobody,
		Detail: "nothing at this console covers the request, and no other position has it either"})
}

// otherChannel reports whether a role is somebody else on another channel.
func (m *Module) otherChannel(ctx context.Context, input contract.Input, role contract.Role) bool {
	channel := m.channelFor(ctx, input, role)
	return channel == 0 || channel != input.Station.FrequencyHz
}

// instead is Delivery's sentence for the step chosen, or nil for none.
func (m *Module) instead(ctx context.Context, input contract.Input, key string) contract.Words {
	switch key {
	case insteadGround:
		return m.elsewhereOn(ctx, input, "instead_ground", contract.RoleGround)
	case insteadTower:
		return m.elsewhereOn(ctx, input, "instead_tower", contract.RoleTower)
	case insteadClearance:
		return line("instead_clearance")
	case insteadVFR:
		return line("instead_vfr")
	default:
		return nil
	}
}

// elsewhereOn is "that is Ground's", with the channel where there is one.
func (m *Module) elsewhereOn(ctx context.Context, input contract.Input, key string, role contract.Role) contract.Words {
	channel := m.channelFor(ctx, input, role)
	if channel == 0 {
		return line(key)
	}
	return line(key+"_on", "frequency", frequency(channel, m.standard(ctx, input)))
}

// heldElsewhere is the reply to a request Delivery holds nothing for: the next
// step, or the sentence it always said.
func (m *Module) heldElsewhere(ctx context.Context, state State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) answer.Reply {

	key := questions.Explain(ctx, m.model, m.options(ctx, state, input), situation,
		input, asked, reason, stateVersion)
	return questions.Directed(replied, input, reason, key, m.instead(ctx, input, key), notMyFactWords(input.Flight.Callsign))
}
