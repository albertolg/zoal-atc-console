package ground

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Ground tells a pilot to do instead of "unable" alone.
//
// "Unable, Ground has no information on that" is true and leaves a pilot
// where they were. When the answer places a request on nothing this position
// holds, Ground asks a second question — of these next steps, which fits — with
// the aircraft's state, its plan and the last exchanges in front of the model,
// and says its own sentence for the step chosen. Every frequency in it is the
// published one, looked up here; none of it authorizes anything.

// The next steps Ground can name, as keys.
const (
	insteadTower       = "tower_handles_it"
	insteadDelivery    = "delivery_handles_it"
	insteadTaxi        = "request_taxi"
	insteadProgressive = "request_progressive_taxi"
	insteadNobody      = answer.Nobody
)

// options is what Ground can tell this pilot to do, now.
func (m *Module) options(ctx context.Context, state State, input contract.Input) []answer.Option {
	var options []answer.Option
	if m.otherChannel(ctx, input, contract.RoleTower) {
		options = append(options, answer.Option{Key: insteadTower,
			Detail: "takeoff, landing, lining up, and anything about using a runway are Tower's"})
	}
	if m.otherChannel(ctx, input, contract.RoleDelivery) {
		options = append(options, answer.Option{Key: insteadDelivery,
			Detail: "the IFR clearance, its route, altitude and squawk are Delivery's"})
	}
	if input.World.Ownship.OnGround {
		if state.Taxi == nil {
			options = append(options, answer.Option{Key: insteadTaxi,
				Detail: "no taxi has been issued; the pilot should ask Ground for taxi, with position and destination"})
		} else {
			options = append(options, answer.Option{Key: insteadProgressive,
				Detail: "taxi was issued; a pilot unsure of where to go can ask for progressive taxi"})
		}
	}
	return append(options, answer.Option{Key: insteadNobody,
		Detail: "nothing at this console covers the request, and no other position has it either"})
}

// otherChannel reports whether a role is somebody else on another channel. A
// role worked on this channel is this person, and telling a pilot to take it
// up with them is telling them to ask again.
func (m *Module) otherChannel(ctx context.Context, input contract.Input, role contract.Role) bool {
	channel := m.channelFor(ctx, input, role)
	return channel == 0 || channel != input.Station.FrequencyHz
}

// instead is Ground's sentence for the step chosen, or "" for none.
func (m *Module) instead(ctx context.Context, input contract.Input, key string) contract.Words {
	switch key {
	case insteadTower:
		return m.elsewhereOn(ctx, input, "position_tower", contract.RoleTower)
	case insteadDelivery:
		return m.elsewhereOn(ctx, input, "position_delivery", contract.RoleDelivery)
	case insteadTaxi:
		return line("instead_taxi")
	case insteadProgressive:
		return line("instead_progressive")
	default:
		return nil
	}
}

func (m *Module) elsewhereOn(ctx context.Context, input contract.Input, owner string, role contract.Role) contract.Words {
	if channel := m.channelFor(ctx, input, role); channel != 0 {
		return line("instead_owner_on", "position", line(owner), "name", contract.Lowercased(line(owner)),
			"frequency", frequency(channel, m.standard(ctx, input)))
	}
	return line("instead_owner", "position", line(owner))
}

// heldElsewhere is the reply to a request Ground holds nothing for: the next step, or
// the sentence it always said.
func (m *Module) heldElsewhere(ctx context.Context, state State, stateVersion uint64,
	input contract.Input, asked answer.Question, situation answer.Situation, reason string) answer.Reply {

	key := questions.Explain(ctx, m.model, m.options(ctx, state, input), situation,
		input, asked, reason, stateVersion)
	return questions.Directed(replied, input, reason, key, m.instead(ctx, input, key), notMyFactWords(input.Flight.Callsign))
}
