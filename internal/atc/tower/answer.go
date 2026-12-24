package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transmission this controller heard perfectly and cannot place.
//
// Tower's share of D49, which is recorded in docs/delivery.md where the
// evidence and the measurement live. A pilot who is understood and whose
// request is on no procedural list used to get "say again", which says the
// words did not arrive — so they repeat themselves and hear it again. Most of
// what a real frequency carries between the procedural exchanges is this.
//
// The three doubts keep the answer they had. A provider that failed, a reading
// below the confidence gate and audio the transcriber could barely read are
// still "say again": nothing arrived, or what arrived is in doubt, and
// reasoning over a reading nobody trusted produces a confident fiction.
//
// What Tower can report is the field's own configuration and its own
// weather, plus whatever it has already cleared this aircraft to do. Nothing
// here is runway authority: saying which runway is in use is not clearing
// anybody onto it, and a clearance read back out is not a second clearance.
//
// What the model chooses is which question was asked. The values are looked up
// here afterwards, by key, so nothing it wrote reaches a radio.

// timerAnswerDue is this controller going to find an answer it could not give
// inside the turn that asked for it. Its deadline is already past when it is
// set: the answering call reasons and takes tens of seconds where a judge takes
// under three, and one activation produces at most one transmission, so the
// wait is spent here rather than with a pilot listening to silence.
const timerAnswerDue = "tower.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it.
const answerTimerID = "tower:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleTower,
	Unplaced: eventTurnUnplaced, Prepared: eventQuestionPrepared,
	Deferred: eventQuestionDeferred, Retired: eventQuestionRetired,
	Answered: eventQuestionAnswered, Elsewhere: eventQuestionElsewhere,
	Unanswered: eventQuestionUnanswered,
	AnswerDue:  timerAnswerDue, TimerID: answerTimerID,
}

// sentences are what a pilot hears where there is no fact to report.
var sentences = answer.Sentences{
	SayAgain: sayAgainWords, StandBy: standByWords, SayRequest: sayYourRequestWords, Replied: replied,
}

const (
	factRunwayInUse    = "runway_in_use"
	factExpectedRunway = "expected_runway"
	factSurfaceWind    = "surface_wind"

	factClearanceIssued = "clearance_issued"
	factGroundFrequency = "ground_frequency"
	factDepartureFreq   = "departure_frequency"
)

// sheet is everything this position can report, right now, for this flight.
//
// Only facts it actually has. A key offered with nothing behind it invites a
// question that cannot be answered, so an element that was never issued and a
// source this console cannot read are left off rather than offered empty.
func (m *Module) sheet(ctx context.Context, state State, input contract.Input) []answer.Fact {
	var facts []answer.Fact
	offer := func(key, detail string) {
		if strings.TrimSpace(detail) == "" {
			return
		}
		facts = append(facts, answer.Fact{Key: key, Detail: detail})
	}

	offer(factRunwayInUse, m.inUse(ctx, input))
	offer(factExpectedRunway, state.ExpectedRunway)
	offer(factSurfaceWind, m.wind(ctx, input).In(contract.LanguageEnglish))
	if state.Clearance != nil {
		offer(factClearanceIssued, state.Clearance.Text)
	}
	for key, role := range map[string]contract.Role{
		factGroundFrequency: contract.RoleGround,
		factDepartureFreq:   contract.RoleDeparture,
	} {
		channel, _ := m.channelFor(ctx, input, role)
		offer(key, channel.SpokenUnder(m.standard(ctx, input)))
	}
	return facts
}

// unplaced is the first of the two transmissions: the pilot is told to stand
// by, and this controller goes to find out what they wanted.
func (m *Module) unplaced(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	category, words, timers := questions.Place(&rec.Recorder, input, sentences, func() int { return len(m.sheet(ctx, state, input)) })
	return rec.speak(input, category, words, timers...)
}

// answering is the second transmission: what the pilot was asking about, said
// in this controller's own words.
func (m *Module) answering(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	turn := questions.Due(&rec.Recorder, state.Asking, input)
	switch turn.Step {
	case answer.NothingOwed:
		return rec.Silent("tower_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("tower_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, turn.Words())
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_tower_frequency")
	case answer.Prepare, answer.NoReply, answer.OpenNoReply:
		// Worked out below.
	}
	// Worked out now, said on the next activation.
	rec.Add(eventQuestionPrepared, m.prepareAnswer(ctx, state, stateVersion, input, *state.Asking))
	return rec.Silent("tower_answer_prepared", turn.Timer)
}

// prepareAnswer is the answer to the question the pilot was stood by for: the
// event that records it and what is said.
func (m *Module) prepareAnswer(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) answer.Reply {
	found := m.find(ctx, state, stateVersion, input, asked)
	if found.Elsewhere {
		// Understood, and not a fact this position holds. The reason is the
		// model's prose about what they wanted: recorded, never spoken, and
		// the context for choosing what to tell the pilot to do instead.
		return m.heldElsewhere(ctx, state, stateVersion, input, asked, found.Situation, found.Reason)
	}
	return questions.Report(sentences, input, found, m.report(ctx, state, input, found.Keys))
}

// find is which of the facts here the stood-by question was about.
func (m *Module) find(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) answer.Finding {
	// What else is known about the flight, gathered once: the answer reads
	// the exchanges before this one, and the explanation after "unable"
	// reads those with the aircraft and its plan.
	situation := answer.Situate(ctx, input, asked, m.plans, m.exchanges)
	return questions.Find(ctx, m.model, m.sheet(ctx, state, input), nil, situation, input, asked, stateVersion)
}

// report is what this controller says about the facts that were asked for.
// Every value is looked up again rather than taken from the answer.
func (m *Module) report(ctx context.Context, state State, input contract.Input, keys []string) contract.Words {
	var parts []contract.Words
	for _, key := range keys {
		if said := m.phrase(ctx, state, input, key); said != nil {
			parts = append(parts, said)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return then(joined(", ", parts...), ".")
}

// phrase is one fact, said the way this position says it.
func (m *Module) phrase(ctx context.Context, state State, input contract.Input, key string) contract.Words {
	switch key {
	case factRunwayInUse:
		runway := m.inUse(ctx, input)
		if runway == "" {
			return nil
		}
		// The field's runway, reported. It says which one is in use and never
		// that this aircraft may use it.
		return line("fact_runway_in_use", "runway", spokenRunway(runway))
	case factExpectedRunway:
		if strings.TrimSpace(state.ExpectedRunway) == "" {
			return nil
		}
		return line("fact_expecting", "runway", spokenRunway(state.ExpectedRunway))
	case factSurfaceWind:
		// The field's own report and only while it is current, which is the
		// same rule a takeoff clearance uses: an old wind is the number a pilot
		// sets their expectations by.
		return m.wind(ctx, input)
	case factClearanceIssued:
		if state.Clearance == nil || strings.TrimSpace(state.Clearance.Text) == "" {
			return nil
		}
		// The words that went out, said again. Not a new clearance: the same
		// authority, reported, which is what a pilot asking has asked for.
		return line("fact_you_have", "clearance", state.Clearance.Words())
	case factGroundFrequency:
		channel, _ := m.channelFor(ctx, input, contract.RoleGround)
		if channel == 0 {
			return nil
		}
		return line("fact_ground", "frequency", frequency(channel, m.standard(ctx, input)))
	case factDepartureFreq:
		channel, _ := m.channelFor(ctx, input, contract.RoleDeparture)
		if channel == 0 {
			return nil
		}
		return line("fact_departure", "frequency", frequency(channel, m.standard(ctx, input)))
	default:
		// A key this controller offered and cannot say is a bug in the sheet
		// rather than in the answer, and saying nothing keeps it off the radio.
		return nil
	}
}
