package approach

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Answers to a transmission this controller read confidently and cannot place
// on its procedural list. The reasoning is in docs/delivery.md.
//
// "Say again" is kept for doubt: a provider that failed, a reading below the
// confidence gate, or audio the transcriber could barely read.
//
// Approach can report what it has cleared, the field's own weather and the
// Tower channel it hands to. Nothing here clears an approach or a descent:
// reading out the approach an aircraft already holds is not issuing it again.
//
// The model chooses only which question was asked. The values are looked up
// here afterwards, by key, so nothing it wrote reaches a radio.

// timerAnswerDue starts the search for an answer that could not be given inside
// the turn that asked for it. Its deadline is already past when it is set. The
// answering call takes tens of seconds and one activation produces at most one
// transmission, so the pilot is told to stand by first.
const timerAnswerDue = "approach.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it.
const answerTimerID = "approach:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleApproach,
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
	factApproachCleared = "approach_cleared"
	factLandingRunway   = "landing_runway"
	factCeiling         = "field_ceiling_ft"
	factVisibility      = "field_visibility_m"
	factRadarIdentified = "radar_identified"
	factTowerFrequency  = "tower_frequency"
)

// sheet is everything this position can report now for this flight. A fact with
// no value is left off, because a key offered with nothing behind it invites a
// question that cannot be answered.
func (m *Module) sheet(ctx context.Context, state State, input contract.Input) []answer.Fact {
	var facts []answer.Fact
	offer := func(key, detail string) {
		if strings.TrimSpace(detail) == "" {
			return
		}
		facts = append(facts, answer.Fact{Key: key, Detail: detail})
	}

	if state.Approach != nil {
		offer(factApproachCleared, state.Approach.Text)
	}
	if state.Runway != "" {
		offer(factLandingRunway, state.Runway)
	} else if runway, known := m.runwayInUse(ctx, input); known {
		offer(factLandingRunway, "expect "+runway+", the runway in use")
	}
	if observation, found := m.observed(ctx, input); found {
		if observation.CeilingFtAGL() > 0 {
			offer(factCeiling, strconv.Itoa(observation.CeilingFtAGL()))
		}
		if observation.VisibilityMeters > 0 {
			offer(factVisibility, strconv.Itoa(observation.VisibilityMeters))
		}
	}
	if state.Identified {
		offer(factRadarIdentified, "radar contact")
	}
	if channel, published := m.channelFor(ctx, input, contract.RoleTower); published == 1 {
		if spoken := channel.SpokenUnder(m.standard(ctx, input)); spoken != "" {
			offer(factTowerFrequency, spoken)
		}
	}
	return facts
}

// unplaced is the first of the two transmissions: the pilot is told to stand by
// while this controller works out what they wanted.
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
		return rec.Silent("approach_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("approach_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, turn.Words())
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_approach_frequency")
	case answer.Prepare, answer.NoReply, answer.OpenNoReply:
		// Prepared below.
	}
	// Prepared in this activation and said on the next.
	rec.Add(eventQuestionPrepared, m.prepareAnswer(ctx, state, stateVersion, input, *state.Asking))
	return rec.Silent("approach_answer_prepared", turn.Timer)
}

// prepareAnswer is the answer to the question the pilot was stood by for: the
// event that records it and what is said.
func (m *Module) prepareAnswer(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) answer.Reply {
	found := m.find(ctx, state, stateVersion, input, asked)
	if found.Elsewhere {
		// Understood, and not a fact this position holds. The reason is the
		// model's prose about what they wanted. It is recorded and never
		// spoken, and is the context for choosing what to tell the pilot to do
		// instead.
		return m.heldElsewhere(ctx, state, stateVersion, input, asked, found.Situation, found.Reason)
	}
	return questions.Report(sentences, input, found, m.report(ctx, state, input, found.Keys))
}

// find is which of the facts here the stood-by question was about.
func (m *Module) find(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) answer.Finding {
	// The answer reads the exchanges before this one, and the explanation after
	// "unable" reads those with the aircraft and its plan.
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
	case factApproachCleared:
		if state.Approach == nil || strings.TrimSpace(state.Approach.Text) == "" {
			return nil
		}
		return line("fact_you_have", "clearance", state.Approach.Words())
	case factLandingRunway:
		if strings.TrimSpace(state.Runway) != "" {
			return line("fact_runway", "runway", state.Runway)
		}
		return m.expectRunway(ctx, state, input)
	case factCeiling:
		observation, found := m.observed(ctx, input)
		if !found || observation.CeilingFtAGL() <= 0 {
			return nil
		}
		// The same observation the visual approach is allowed or refused on.
		// Reporting it decides nothing.
		return line("fact_ceiling", "level", spokenAltitude(observation.CeilingFtAGL()))
	case factVisibility:
		observation, found := m.observed(ctx, input)
		if !found || observation.VisibilityMeters <= 0 {
			return nil
		}
		return line("fact_visibility", "distance", spokenVisibility(observation.VisibilityMeters, m.standard(ctx, input)))
	case factRadarIdentified:
		if !state.Identified {
			return nil
		}
		if m.standard(ctx, input).ICAOFamily() {
			return line("fact_identified")
		}
		return line("fact_radar_contact")
	case factTowerFrequency:
		channel, published := m.channelFor(ctx, input, contract.RoleTower)
		if published != 1 {
			// A field working several Tower positions gets none of them named,
			// as in the handoff.
			return nil
		}
		if channel == 0 {
			return nil
		}
		return line("fact_tower", "frequency", frequency(channel, m.standard(ctx, input)))
	default:
		// An offered key with no phrase is a bug in the sheet. Saying nothing
		// keeps it off the radio.
		return nil
	}
}

// runwayInUse is the runway this facility is landing on, where it is known.
func (m *Module) runwayInUse(ctx context.Context, input contract.Input) (string, bool) {
	if m.inUse == nil {
		return "", false
	}
	inUse, known, err := m.inUse.InUse(ctx, input.Station.Facility, contract.FiledQuery(ctx, m.plans, input.Flight.ID, input.Station.Facility, contract.ArrivalQuery(input)))
	if err != nil || !known || strings.TrimSpace(inUse.Runway) == "" {
		return "", false
	}
	return inUse.Runway, true
}

// expectRunway is the runway an arrival should brief and the approach this
// position would run them onto, the ILS where the runway has one.
func (m *Module) expectRunway(ctx context.Context, state State, input contract.Input) contract.Words {
	runway, known := m.runwayInUse(ctx, input)
	if !known {
		return nil
	}
	said := line("expect_runway", "runway", spokenRunway(runway))
	field, issue := m.field(ctx, input)
	if issue != "" {
		return said
	}
	if state.Requested == nil && m.visualExpected(ctx, state, input, field, runway) {
		return line("expect_visual", "runway", spokenRunway(runway))
	}
	if chosen, _, expecting := m.expectedFor(ctx, state, input, runway); expecting {
		if kind := chosen.SpokenName(); kind != "" {
			return line("expect_kind_runway", "approach", kind, "runway", spokenRunway(runway))
		}
	}
	return said
}
