package oceanic

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transmission this controller heard perfectly and cannot place.
//
// Oceanic's share of D49, which is recorded in docs/delivery.md where the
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
// What Oceanic can report is the level it assigned and what the pilot last
// reported to it. There is no radar here, so there is no observed position
// and no traffic to report — a sheet that does not carry something is this
// position's answer to whether it can be said.
//
// What the model chooses is which question was asked. The values are looked up
// here afterwards, by key, so nothing it wrote reaches a radio.

// timerAnswerDue is this controller going to find an answer it could not give
// inside the turn that asked for it. Its deadline is already past when it is
// set: the answering call reasons and takes tens of seconds where a judge takes
// under three, and one activation produces at most one transmission, so the
// wait is spent here rather than with a pilot listening to silence.
const timerAnswerDue = "oceanic.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it.
const answerTimerID = "oceanic:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleOceanic,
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

// The facts this position can report, as keys. Constants because the key is
// what comes back from the shared question and what the value is looked up by.
const (
	factAssignedLevel   = "assigned_level_ft"
	factReportedLevel   = "reported_level_ft"
	factNextFix         = "next_fix"
	factReportsReceived = "position_reports_received"
)

// sheet is everything this position can report, right now, for this flight.
//
// Only facts it actually has. A key offered with nothing behind it invites a
// question that cannot be answered, so an element that was never issued and a
// source this console cannot read are left off rather than offered empty.
func (m *Module) sheet(state State) []answer.Fact {
	var facts []answer.Fact
	offer := func(key, detail string) {
		if strings.TrimSpace(detail) == "" {
			return
		}
		facts = append(facts, answer.Fact{Key: key, Detail: detail})
	}

	if state.Assigned != nil && state.Assigned.AltitudeFt > 0 {
		offer(factAssignedLevel, strconv.Itoa(state.Assigned.AltitudeFt))
	}
	if state.ReportedAltitudeFt > 0 {
		offer(factReportedLevel, strconv.Itoa(state.ReportedAltitudeFt))
	}
	offer(factNextFix, state.NextFix)
	if state.Reports > 0 {
		offer(factReportsReceived, strconv.FormatUint(state.Reports, 10))
	}
	return facts
}

// unplaced is the first of the two transmissions: the pilot is told to stand
// by, and this controller goes to find out what they wanted.
func (m *Module) unplaced(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.Emergency != nil {
		// Nobody in an emergency is stood by while this position reasons about
		// what they meant.
		return emergencyIntentions(rec, input)
	}
	category, words, timers := questions.Place(&rec.Recorder, input, sentences, func() int { return len(m.sheet(state)) })
	return rec.speak(input, category, words, timers...)
}

// answering is the second transmission: what the pilot was asking about, said
// in this controller's own words.
func (m *Module) answering(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	turn := questions.Due(&rec.Recorder, state.Asking, input)
	switch turn.Step {
	case answer.NothingOwed:
		return rec.Silent("oceanic_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("oceanic_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, turn.Words())
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_oceanic_frequency")
	case answer.Prepare, answer.NoReply, answer.OpenNoReply:
		// Worked out below.
	}
	// Worked out now, said on the next activation.
	rec.Add(eventQuestionPrepared, m.prepareAnswer(ctx, state, stateVersion, input, *state.Asking))
	return rec.Silent("oceanic_answer_prepared", turn.Timer)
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
	return questions.Report(sentences, input, found, m.reportFacts(state, input, found.Keys))
}

// find is which of the facts here the stood-by question was about.
func (m *Module) find(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) answer.Finding {
	// What else is known about the flight, gathered once: the answer reads
	// the exchanges before this one, and the explanation after "unable"
	// reads those with the aircraft and its plan.
	situation := answer.Situate(ctx, input, asked, m.plans, m.exchanges)
	return questions.Find(ctx, m.model, m.sheet(state), nil, situation, input, asked, stateVersion)
}

// reportFacts is what this controller says about the facts that were asked
// for. Named apart from report, which is this package's position report.
// Every value is looked up again rather than taken from the answer.
func (m *Module) reportFacts(state State, input contract.Input, keys []string) contract.Words {
	var parts []contract.Words
	for _, key := range keys {
		if said := m.phrase(state, input, key); said != nil {
			parts = append(parts, said)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return then(joined(", ", parts...), ".")
}

// phrase is one fact, said the way this position says it.
func (m *Module) phrase(state State, input contract.Input, key string) contract.Words {
	switch key {
	case factAssignedLevel:
		if state.Assigned == nil || state.Assigned.AltitudeFt <= 0 {
			return nil
		}
		return assignWords("maintain", state.Assigned.AltitudeFt, input.Station.Standard())
	case factReportedLevel:
		if state.ReportedAltitudeFt <= 0 {
			return nil
		}
		// What the pilot told this position, read back to them. Without radar
		// it is the only altitude here that is not an assignment.
		return line("fact_reported", "level", spokenLevel(state.ReportedAltitudeFt))
	case factNextFix:
		if strings.TrimSpace(state.NextFix) == "" {
			return nil
		}
		return line("fact_next_fix", "fix", state.NextFix)
	case factReportsReceived:
		if state.Reports == 0 {
			return nil
		}
		return line("fact_reports", "count", strconv.FormatUint(state.Reports, 10))
	default:
		// A key this controller offered and cannot say is a bug in the sheet
		// rather than in the answer, and saying nothing keeps it off the radio.
		return nil
	}
}
