package departure

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transmission this controller heard perfectly and cannot place.
//
// Departure's share of D49, which is recorded in docs/delivery.md where the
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
// What Departure can report is what it has assigned and what it can see.
// It has no station directory, so it names no other position's frequency;
// the handoff says that when it happens. Nothing here is an instruction.
//
// What the model chooses is which question was asked. The values are looked up
// here afterwards, by key, so nothing it wrote reaches a radio.

// timerAnswerDue is this controller going to find an answer it could not give
// inside the turn that asked for it. Its deadline is already past when it is
// set: the answering call reasons and takes tens of seconds where a judge takes
// under three, and one activation produces at most one transmission, so the
// wait is spent here rather than with a pilot listening to silence.
const timerAnswerDue = "departure.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it.
const answerTimerID = "departure:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleDeparture,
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
	factClearedAltitude  = "cleared_altitude_ft"
	factAssignedHeading  = "assigned_heading"
	factRadarIdentified  = "radar_identified"
	factDepartureRunway  = "departure_runway"
	factObservedAltitude = "observed_altitude_ft"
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

	if cleared := clearedNow(state); cleared > 0 {
		offer(factClearedAltitude, strconv.Itoa(cleared))
	}
	if vector, on := m.onVectors(ctx, state, input); on && m.turnClears(ctx, input, vector, assignedAltitude(state)) {
		offer(factAssignedHeading, strconv.Itoa(vector.HeadingDeg))
	}
	if state.Identified {
		offer(factRadarIdentified, "radar contact")
	}
	offer(factDepartureRunway, state.DepartureRunway)
	if altitude := int(input.World.Ownship.AltitudeFtMSL); altitude > 0 {
		offer(factObservedAltitude, strconv.Itoa(altitude))
	}
	return facts
}

// unplaced is the first of the two transmissions: the pilot is told to stand
// by, and this controller goes to find out what they wanted.
func (m *Module) unplaced(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.Emergency != nil {
		// Nobody in an emergency is stood by while this position reasons about
		// what they meant.
		return emergencyIntentions(rec, input)
	}
	category, words, timers := questions.Place(&rec.Recorder, input, sentences, func() int { return len(m.sheet(ctx, state, input)) })
	return rec.speak(input, category, words, timers...)
}

// answering is the second transmission: what the pilot was asking about, said
// in this controller's own words.
func (m *Module) answering(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	turn := questions.Due(&rec.Recorder, state.Asking, input)
	switch turn.Step {
	case answer.NothingOwed:
		return rec.Silent("departure_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("departure_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, turn.Words())
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_departure_frequency")
	case answer.Prepare, answer.NoReply, answer.OpenNoReply:
		// Worked out below.
	}
	// Worked out now, said on the next activation.
	rec.Add(eventQuestionPrepared, m.prepareAnswer(ctx, state, stateVersion, input, *state.Asking))
	return rec.Silent("departure_answer_prepared", turn.Timer)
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
	case factClearedAltitude:
		cleared := clearedNow(state)
		if cleared <= 0 {
			return nil
		}
		field, _ := m.field(ctx, input)
		return assignWords(verbMaintain, cleared, field)
	case factAssignedHeading:
		vector, on := m.onVectors(ctx, state, input)
		if !on || !m.turnClears(ctx, input, vector, assignedAltitude(state)) {
			return nil
		}
		return line("fact_assigned_heading", "heading", spokenHeading(vector.HeadingDeg))
	case factRadarIdentified:
		if !state.Identified {
			return nil
		}
		if m.standard(ctx, input).ICAOFamily() {
			return line("fact_identified")
		}
		return line("fact_radar_contact")
	case factDepartureRunway:
		if strings.TrimSpace(state.DepartureRunway) == "" {
			return nil
		}
		return line("fact_departed_runway", "runway", state.DepartureRunway)
	case factObservedAltitude:
		altitude := int(input.World.Ownship.AltitudeFtMSL)
		if altitude <= 0 {
			return nil
		}
		// What the console sees, said as an observation. It is never the level
		// the aircraft is cleared to and never an instruction to be at it.
		return line("fact_show_you_at", "level", spokenAltitude(altitude, false))
	default:
		// A key this controller offered and cannot say is a bug in the sheet
		// rather than in the answer, and saying nothing keeps it off the radio.
		return nil
	}
}

// clearedNow is the altitude the aircraft is cleared to now: the climb this
// position gave, once it was read back, and otherwise the level on the strip
// it was handed over with. The strip's level alone answered "confirm cleared
// altitude" with the departure clearance's altitude after a climb above it.
func clearedNow(state State) int {
	if climb := state.Climb; climb != nil && climb.ReadBack && climb.AltitudeFt > 0 {
		return climb.AltitudeFt
	}
	return state.ClearedAltitudeFt
}
