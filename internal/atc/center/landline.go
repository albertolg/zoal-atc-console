package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Center asking the destination's approach position, on the pilot's behalf,
// what an arrival should expect (docs/architecture/lookups.md, the landline).
//
// "What approach are they running into Ottawa?" is Ottawa Arrival's to know:
// it decides the approach. A centre controller asked that picks up the
// landline. Here that is a coordination addressed to the destination's
// published approach position, which answers from its own policy; Center
// says the answer when it comes, with whatever else the pilot asked, and
// without it after twenty seconds. The pilot was stood by already, so the
// call costs them nothing they can hear.

const (
	lookupAsk = "ask_position"
	// askArrival is the one position Center phones: the approach position
	// at the field the aircraft is going to.
	askArrival = "destination_approach"
)

// outgoing is a question to put to another position before the pilot can be
// answered.
type outgoing struct {
	answer.Inquiring
	to contract.StationView
	// open is the open tier stopped on a call that has to wait, in place of
	// a closed question.
	open *answer.OpenState
}

// arrivalDesk is the destination's approach position and how Center says it.
func (m *Module) arrivalDesk(ctx context.Context, input contract.Input) (contract.StationView, string, bool) {
	if m.stations == nil {
		return contract.StationView{}, "", false
	}
	field := m.destination(ctx, input)
	if field == "" {
		return contract.StationView{}, "", false
	}
	station, found := m.published(ctx, field, contract.RoleApproach, input.World.Ownship)
	if !found || station.ID == "" {
		return contract.StationView{}, "", false
	}
	return station, spokenPosition(m.calledAs(ctx, station)), true
}

// askLookup is the landline as a lookup, offered only where there is somebody
// to phone.
func (m *Module) askLookup(ctx context.Context, input contract.Input) (answer.Lookup, bool) {
	_, name, found := m.arrivalDesk(ctx, input)
	if !found {
		return answer.Lookup{}, false
	}
	topics := make([]string, 0, len(contract.InquiryTopics))
	for _, topic := range contract.InquiryTopics {
		topics = append(topics, string(topic))
	}
	return answer.Lookup{Key: lookupAsk,
		Args: []answer.Arg{{Name: "position", Values: []string{askArrival}}, {Name: "topic", Values: topics}},
		Detail: "phone " + name + ", the approach position at the destination, and ask it one thing: " +
			"runway_in_use is the runway arrivals there should expect, expected_approach is the approach it is running and to which runway",
	}, true
}

// inquiring takes the landline call out of what the answer named, if there is
// one, and leaves the rest to be said with its reply.
func (m *Module) inquiring(ctx context.Context, input contract.Input, found answer.Finding) (*outgoing, bool) {
	var ask *answer.Call
	var rest []string
	for i := range found.Calls {
		if found.Calls[i].Key == lookupAsk && ask == nil {
			ask = &found.Calls[i]
			continue
		}
		rest = append(rest, found.Calls[i].String())
	}
	if ask == nil || len(ask.Args) != 2 {
		return nil, false
	}
	station, name, reachable := m.arrivalDesk(ctx, input)
	if !reachable {
		return nil, false
	}
	return &outgoing{
		to: station,
		ID: input.EventID + ":inquiry", Topic: contract.InquiryTopic(ask.Args[1]),
		Station: station.ID, Name: name, Keys: found.Keys, Calls: rest,
	}, true
}

// inquiryAnswered is the destination's approach position answering. The
// reply is worked into the answer now and said on the next activation, like
// every prepared answer, so anything the pilot said meanwhile is heard first.
func (m *Module) inquiryAnswered(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	reply, waiting, ours := questions.Replied(state.Asking, input)
	if !ours {
		if answered, open, opened := questions.OpenReplied(state.Asking, input); opened {
			return m.openAnswered(ctx, rec, state, input, answered, open)
		}
		return rec.Silent("center_inquiry_answer_not_awaited")
	}
	keys, calls := waiting.Rest()
	said := then(inquiryWords(waiting, reply), ".")
	if rest := m.report(ctx, state, input, keys, calls); rest != nil {
		said = joined(", ", inquiryWords(waiting, reply), rest)
	}
	reported := append(append([]string{}, keys...), waiting.Calls...)
	reported = append(reported, lookupAsk+":"+askArrival+":"+string(waiting.Topic))
	rec.Add(eventQuestionPrepared, replied(input, address(input.Flight.Callsign, said), func(text string) answer.Reply {
		return questions.Reporting(reported, text)
	}))
	return rec.Silent("center_inquiry_answered", questions.Resume(input))
}

// withoutReply is the answer when the position asked never answered: what
// Center can say on its own, and where the pilot will get the rest.
func (m *Module) withoutReply(ctx context.Context, state State, input contract.Input, waiting answer.Inquiring) answer.Reply {
	callsign := input.Flight.Callsign
	keys, calls := waiting.Rest()
	if rest := m.report(ctx, state, input, keys, calls); rest != nil {
		return replied(input, address(callsign, line("approach_rest_after_handoff", "words", unstopped(rest))), func(text string) answer.Reply {
			return questions.Reporting(append(append([]string{}, keys...), waiting.Calls...), text)
		})
	}
	return replied(input, address(callsign, m.instead(ctx, input, insteadApproach)), func(text string) answer.Reply {
		return questions.Explained("inquiry_unanswered", insteadApproach, text)
	})
}

// inquiryWords is the reply, said as relayed: "Ottawa Arrival advises expect
// the ILS approach runway two five".
func inquiryWords(waiting answer.Inquiring, reply contract.InquiryAnswer) contract.Words {
	var name = literal(strings.TrimSpace(waiting.Name))
	if strings.TrimSpace(waiting.Name) == "" {
		name = line("position_approach")
	}
	if !reply.Known || strings.TrimSpace(reply.Runway) == "" {
		return line("no_runway_yet", "position", name)
	}
	if reply.Topic == contract.InquiryExpectedApproach && reply.Approach != "" {
		return line("advises_expect_approach", "position", name, "approach", reply.Approach, "runway", spokenRunway(reply.Runway))
	}
	return line("advises_landing_runway", "position", name, "runway", spokenRunway(reply.Runway))
}

// unstopped is words without the full stop they end on.
func unstopped(words contract.Words) contract.Words {
	return func(language contract.Language) string { return strings.TrimSuffix(words.In(language), ".") }
}
