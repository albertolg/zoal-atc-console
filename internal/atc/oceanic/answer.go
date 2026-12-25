package oceanic

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A transmission this controller heard clearly and cannot place.
//
// The pilot is told to stand by, and is then given a fact this position holds.
// "Say again" is kept for a provider that failed, a reading below the
// confidence gate and audio the transcriber could barely read, where the words
// themselves are in doubt.
//
// Oceanic can report the level it assigned and what the pilot last reported. It
// has no radar, so it has no observed position and no traffic to give.
//
// The model only chooses which facts were asked for. The values are looked up
// here by key, so nothing the model wrote reaches the radio. docs/delivery.md
// has the evidence behind this design.

// timerAnswerDue fires when it is time to work out the answer to a question the
// pilot was stood by for. Its deadline has already passed when it is set: an
// activation produces at most one transmission, and the slow answering call
// should run after the pilot has heard "stand by".
const timerAnswerDue = "oceanic.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it.
const answerTimerID = "oceanic:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names.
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

// The facts this position can report, as keys. The shared question returns a
// key, and the value is looked up by it.
const (
	factAssignedLevel   = "assigned_level_ft"
	factReportedLevel   = "reported_level_ft"
	factNextFix         = "next_fix"
	factReportsReceived = "position_reports_received"
)

// sheet is everything this position can report now for this flight. A fact it
// does not hold is left off, because a key with no value invites a question
// that cannot be answered.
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
		// An aircraft in an emergency is asked its intentions, never told to
		// stand by.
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
		// The reason is the model's own prose. It is recorded and used to
		// choose the next step, but never spoken.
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

// reportFacts is what this controller says about the facts that were asked for.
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
		// Without radar, this is the only altitude here that is not an
		// assignment.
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
		// An unknown key is a bug in the sheet. Saying nothing keeps it off the
		// radio.
		return nil
	}
}
