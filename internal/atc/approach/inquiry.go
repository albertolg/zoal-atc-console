package approach

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Another position asking this one, over the landline, what an arrival should
// expect (docs/architecture/lookups.md, the landline).
//
// The centre working an arrival two hundred miles out is asked "what approach
// are they running into Ottawa?" and phones Ottawa Arrival. The answer is the
// one this position would give the pilot itself — the runway in use and the
// approach it runs onto it — read from the same policy, so the centre can
// never tell a pilot something this position would not. Answering takes on
// nothing: the aircraft is not on this frequency and is not this position's
// until it is handed over, so no state is written.
func (m *Module) answerInquiry(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	asked, readable := input.Coordination.Inquiry()
	if !readable {
		return rec.Silent("approach_inquiry_unreadable")
	}
	inquriyAnswer := contract.InquiryAnswer{ID: asked.ID, Topic: asked.Topic, Station: input.Station.ID}
	switch asked.Topic {
	case contract.InquiryQuestion:
		inquriyAnswer.Facts = m.factsFor(ctx, state, input, asked)
		inquriyAnswer.Known = len(inquriyAnswer.Facts) > 0
	case contract.InquiryRunwayInUse:
		inquriyAnswer.Runway, inquriyAnswer.Known = m.runwayInUse(ctx, input)
	case contract.InquiryExpectedApproach:
		if procedure, runway, found := m.expectedApproach(ctx, input, ""); found && procedure.SpokenName() != "" {
			inquriyAnswer.Runway, inquriyAnswer.Approach, inquriyAnswer.Known = runway, procedure.SpokenName(), true
		} else if runway, known := m.runwayInUse(ctx, input); known {
			// A runway with no instrument approach published is still the
			// runway to expect; the asker says that much and no more.
			inquriyAnswer.Runway, inquriyAnswer.Known = runway, true
		}
	}
	rec.Coordination = append(rec.Coordination,
		contract.AnswerInquiry(*input.Coordination, contract.RoleApproach, inquriyAnswer))
	return rec.Silent("approach_inquiry_answered")
}

// factsFor answers a question in words the way this position answers a
// pilot's: its own answer desk picks which of the facts it holds were asked
// about, and the answer is those facts as values, "key: value", never a
// sentence. The centre that asked writes its own sentence, checked against
// them. Nothing chosen is nothing known.
func (m *Module) factsFor(ctx context.Context, state State, input contract.Input, asked contract.Inquiry) []string {
	question := strings.TrimSpace(asked.Question)
	facts := m.sheet(ctx, state, input)
	if question == "" || len(facts) == 0 || m.model == nil {
		return nil
	}
	asking := input
	asking.EventID = asked.ID
	asking.Transcript = &contract.Transcript{Text: question, Confidence: 1, TurnID: asked.ID}
	// Inside the asker's wait, so an answer that comes is one it still hears.
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	found, err := answer.Ask(ctx, answer.Request{Model: m.model, Role: contract.RoleApproach, Facts: facts, Input: asking})
	if err != nil || !found.Answered() {
		return nil
	}
	held := make(map[string]string, len(facts))
	for _, fact := range facts {
		held[fact.Key] = fact.Detail
	}
	var said []string
	for _, key := range found.Keys {
		if value := held[key]; value != "" {
			said = append(said, key+": "+value)
		}
	}
	return said
}
