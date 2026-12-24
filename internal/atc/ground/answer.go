package ground

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transmission this controller heard perfectly and cannot place.
//
// Ground's share of D49, which is Delivery's finding and every role's problem.
// A pilot who is understood and whose request is on no procedural list used to
// get "say again", which says the words did not arrive — so they repeat
// themselves, and hear it again. Most of what a real frequency carries between
// the taxi instructions is this.
//
// The three doubts keep the answer they had. A provider that failed, a reading
// below the confidence gate and audio the transcriber could barely read are all
// still "say again": nothing arrived, or what arrived is in doubt, and
// reasoning over a reading nobody trusted produces a confident fiction.
//
// What this controller can report is its own, and it is deliberately narrow.
// Ground owns none of the pavement, so the runway in use is a fact it reads
// rather than an authority it holds, and nothing here approves a crossing, a
// taxi or a push. The values are looked up here after the shared question picks
// which fact was wanted, so nothing the model wrote reaches a radio.

// timerAnswerDue is Ground going to find an answer it could not give inside the
// turn that asked for it. Its deadline is already past when it is set: the wait
// that matters is the model's, and it is spent on the activation this produces
// rather than with a pilot listening to silence.
const timerAnswerDue = "ground.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it. A pilot gets one stand-by and one
// answer, about the thing they said last.
const answerTimerID = "ground:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleGround,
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

// The facts Ground can report, as keys.
const (
	factRunwayInUse       = "runway_in_use"
	factTaxiRoute         = "assigned_taxi_route"
	factTaxiDestination   = "taxi_destination"
	factHoldShort         = "hold_short_of"
	factTowerFrequency    = "tower_frequency"
	factDeliveryFrequency = "delivery_frequency"
	factAircraftPosition  = "aircraft_position"
	factAwayAtTower       = "handed_to_tower_for"
)

// sheet is everything this position can report, right now, for this flight.
//
// Only facts it actually has: an instruction that was never issued and a field
// whose configuration this console cannot read are left off rather than offered
// empty, because a key with nothing behind it invites a question that cannot be
// answered.
func (m *Module) sheet(ctx context.Context, state State, input contract.Input) []answer.Fact {
	var facts []answer.Fact
	offer := func(key, detail string) {
		if strings.TrimSpace(detail) == "" {
			return
		}
		facts = append(facts, answer.Fact{Key: key, Detail: detail})
	}

	offer(factRunwayInUse, m.inUse(ctx, input))
	if spoken := m.channelFor(ctx, input, contract.RoleTower).SpokenUnder(m.standard(ctx, input)); spoken != "" {
		offer(factTowerFrequency, spoken)
	}
	if spoken := m.channelFor(ctx, input, contract.RoleDelivery).SpokenUnder(m.standard(ctx, input)); spoken != "" {
		offer(factDeliveryFrequency, spoken)
	}
	if taxi := state.Taxi; taxi != nil {
		offer(factTaxiDestination, taxi.Destination)
		offer(factTaxiRoute, strings.Join(taxi.Route, " "))
		offer(factHoldShort, taxi.HoldShort)
	}
	offer(factAwayAtTower, state.AwayAtTower)
	// Where the aircraft is, which on a surface is the question a lost pilot
	// actually asks. Reported as the console sees it and never as a clearance
	// to go anywhere.
	if input.World.Ownship.OnGround {
		offer(factAircraftPosition, "on the ground, "+
			strconv.Itoa(int(input.World.Ownship.GroundspeedKts))+" knots")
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
		return rec.Silent("ground_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("ground_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, turn.Words())
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_ground_frequency")
	case answer.Prepare, answer.NoReply, answer.OpenNoReply:
		// Worked out below.
	}
	// Worked out now, said on the next activation.
	rec.Add(eventQuestionPrepared, m.prepareAnswer(ctx, state, stateVersion, input, *state.Asking))
	return rec.Silent("ground_answer_prepared", turn.Timer)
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
		// The field's runway, reported. Ground owns none of the pavement, so
		// this says which one is in use and never that anybody may use it.
		return line("fact_runway_in_use", "runway", spokenRunway(runway))
	case factTaxiRoute:
		if state.Taxi == nil || len(state.Taxi.Route) == 0 {
			return nil
		}
		return line("fact_route", "route", spokenRoute(state.Taxi.Route, state.Taxi.AlongRunways...))
	case factTaxiDestination:
		if state.Taxi == nil || strings.TrimSpace(state.Taxi.Destination) == "" {
			return nil
		}
		return line("fact_destination", "place", state.Taxi.Destination)
	case factHoldShort:
		if state.Taxi == nil || strings.TrimSpace(state.Taxi.HoldShort) == "" {
			return nil
		}
		return line("fact_hold_short", "runway", spokenRunway(state.Taxi.HoldShort))
	case factAwayAtTower:
		if strings.TrimSpace(state.AwayAtTower) == "" {
			return nil
		}
		// The crossing is Tower's to give and Tower's to say. All this
		// position can report is where the aircraft was sent for it.
		return line("fact_with_tower", "runway", spokenRunway(state.AwayAtTower))
	case factTowerFrequency:
		channel := m.channelFor(ctx, input, contract.RoleTower)
		if channel == 0 {
			return nil
		}
		return line("fact_tower", "frequency", frequency(channel, m.standard(ctx, input)))
	case factDeliveryFrequency:
		channel := m.channelFor(ctx, input, contract.RoleDelivery)
		if channel == 0 {
			return nil
		}
		return line("fact_delivery", "frequency", frequency(channel, m.standard(ctx, input)))
	case factAircraftPosition:
		if !input.World.Ownship.OnGround {
			return nil
		}
		return line("fact_on_ground")
	default:
		return nil
	}
}
