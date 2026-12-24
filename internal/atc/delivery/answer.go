package delivery

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transmission this controller heard perfectly and cannot place.
//
// D11, D15 and D30 each took one class of these out of "say again" by giving it
// an intent — a question about the clearance, an acknowledgement, a request
// that is Ground's. What is left is everything else a pilot says that is
// ordinary aviation and on nobody's list, and it is the one case where "say
// again" is not merely unhelpful but false: it tells a pilot the words did not
// arrive, so they repeat them, and hear it again.
//
// Three things reach that branch and only one of them is this. A provider that
// failed and a reading the model was not sure of are both answered "say again"
// still, correctly: nothing was heard, or what was heard is in doubt, and more
// work spent on either produces confident fiction. A confident `unknown` is
// different — it is the model reporting that the words were clear and the
// request is not on this seat's list — and that is what this file answers.
//
// It answers it from an enumeration of what this position holds, and the shared
// question in internal/atc/answer chooses from that enumeration. Which facts go
// on it are Delivery's, the words are Delivery's, and the values are Delivery's:
// the shared question returns a key and this looks the value up, so nothing the
// model wrote reaches a radio.

// timerAnswerDue is Delivery going to find an answer it could not give inside
// the turn that asked for it.
//
// It exists because the answering call reasons, and reasoning takes between
// seventeen and seventy-five seconds against the configured model — where a
// judge takes under three. A pilot cannot hold a frequency for that, and one
// activation produces at most one transmission, so the answer is two: the
// stand-by now, and the answer when there is one. Its deadline is already past
// when it is set, so internal/activation fires it on its next tick rather than
// after a wait; the wait that matters is the model's, and it happens on this
// timer rather than with a pilot listening to silence.
const timerAnswerDue = "delivery.answer_due"

// answerTimerID is fixed rather than derived from the turn.
//
// One question at a time. A pilot who says a second unplaceable thing while the
// first is still being worked on has replaced the question, not added to it,
// and a timer keyed on identity replaces rather than accumulates
// (activation.Timer.Key). Two stand-bys and two answers for one pilot is worse
// than answering the thing they said last.
const answerTimerID = "delivery:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleDelivery,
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

// The facts Delivery can report, as keys.
//
// Constants because the key is what comes back from the shared question and
// what the value is looked up by: a key spelled one way here and another way
// there is a fact this controller cannot speak. Each one is something this
// position already holds — there is no new port in this file.
const (
	factSquawk              = "assigned_squawk"
	factClearedAltitude     = "cleared_altitude_ft"
	factExpectedAltitude    = "expected_altitude_ft"
	factTransitionAltitude  = "transition_altitude_ft"
	factClearanceLimit      = "clearance_limit"
	factRoute               = "cleared_route"
	factProcedure           = "departure_procedure"
	factDepartureFrequency  = "departure_frequency"
	factGroundFrequency     = "ground_frequency"
	factAltimeter           = "altimeter"
	factFieldElevation      = "field_elevation_ft"
	factInformationLetter   = "atis_letter"
	factFiledDestination    = "filed_destination"
	factFiledCruise         = "filed_cruise_ft"
	factTransponderObserved = "transponder_observed"
)

// sheet is everything this position can report, right now, for this flight.
//
// Only facts it actually has. A key offered with nothing behind it is a
// controller inviting a question it cannot answer, so an element the clearance
// does not carry, a field the dataset could not resolve and an observation too
// old to read are all left off rather than offered empty. A sheet that ends up
// empty means there is nothing to ask about, and the caller says so instead of
// asking.
func (m *Module) sheet(ctx context.Context, state State, input contract.Input, filed contract.FlightPlan) []answer.Fact {
	var facts []answer.Fact
	offer := func(key, detail string) {
		if strings.TrimSpace(detail) == "" {
			return
		}
		facts = append(facts, answer.Fact{Key: key, Detail: detail})
	}

	field, issue := m.field(ctx, input)
	if issue == "" {
		offer(factFieldElevation, strconv.Itoa(int(field.ElevationFt)))
		if field.TransitionAltitudeFt > 0 {
			offer(factTransitionAltitude, strconv.Itoa(int(field.TransitionAltitudeFt)))
		}
	}
	offer(factAltimeter, m.pressure(ctx, input).In(contract.LanguageEnglish))

	if clearance := state.Clearance; clearance != nil {
		offer(factSquawk, clearance.Squawk)
		if clearance.InitialFt > 0 {
			offer(factClearedAltitude, strconv.Itoa(clearance.InitialFt))
			offer(factExpectedAltitude, strconv.Itoa(clearance.AltitudeFt))
		} else if clearance.AltitudeFt > 0 {
			offer(factClearedAltitude, strconv.Itoa(clearance.AltitudeFt))
		}
		offer(factClearanceLimit, clearance.Destination)
		offer(factRoute, clearance.Route)
		offer(factProcedure, clearance.Departure)
		if spoken := clearance.DepartureFrequencyHz.SpokenUnder(clearance.Standard); spoken != "" {
			offer(factDepartureFrequency, spoken)
		}
	}
	if spoken := m.channelFor(ctx, input, contract.RoleGround).SpokenUnder(m.standard(ctx, input)); spoken != "" {
		offer(factGroundFrequency, spoken)
	}
	if letter, broadcasting := m.broadcasting(ctx, input); broadcasting {
		offer(factInformationLetter, letter)
	}

	// What the pilot filed, which is a fact about the flight and not about the
	// clearance. Offered even when a clearance exists, because "is the route
	// you have the one we filed" is a question about both.
	offer(factFiledDestination, strings.TrimSpace(filed.Destination))
	if filed.CruiseAltitudeFt > 0 {
		offer(factFiledCruise, strconv.Itoa(int(filed.CruiseAltitudeFt)))
	}

	// The transponder as the simulator reports it. Zero means it reported none,
	// which is not the same as squawking zero, so it is left off.
	if code := input.World.Ownship.SquawkCode; code > 0 {
		offer(factTransponderObserved, fourDigitCode(code))
	}
	return facts
}

// broadcasting is the current information letter, where the field has one and
// this console can read it.
//
// Narrower than information.go's four answers on purpose: this is deciding
// whether there is a letter to report, and "the console cannot see the ATIS"
// and "the field has none" both mean there is not.
func (m *Module) broadcasting(ctx context.Context, input contract.Input) (string, bool) {
	state, broadcast := m.checkInformation(ctx, input, "")
	switch state {
	case informationCurrent, informationStale, informationMissing:
		return broadcast.Letter, strings.TrimSpace(broadcast.Letter) != ""
	default:
		return "", false
	}
}

// minPlaceableWords is the shortest transmission that can be a request. A
// pleasantry or an acknowledgement is judged as one before it gets here.
const minPlaceableWords = 3

// unplaced is the first of the two transmissions: the pilot is told to stand
// by, and this controller goes to find out what they wanted.
//
// Nothing is decided here and nothing is authorized. The words are written down
// because the activation that answers them is a different one, and a controller
// that forgets the question between the stand-by and the answer has stood
// somebody by for nothing.
func (m *Module) unplaced(ctx context.Context, rec *recorder, state State, input contract.Input, filed contract.FlightPlan) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if !contract.Repeating(input.Transcript.Text) && len(strings.Fields(answer.Said(input))) < minPlaceableWords {
		// Not a call. Out of LaGuardia on 24 October the transcriber heard
		// "Transitions." and nothing else, and this stood the pilot by and put
		// the word to the reasoning question for five minutes. A fragment this
		// short names nobody and asks nothing, so it is a transmission in
		// doubt, and the answer to that is "say again". A transmission that
		// repeats itself is in doubt too, and is recorded as that below.
		questions.NotStoodBy(&rec.Recorder, "fragment")
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	category, words, timers := questions.Place(&rec.Recorder, input, sentences, func() int { return len(m.sheet(ctx, state, input, filed)) })
	return rec.speak(input, category, words, timers...)
}

// answering is the second transmission: what the pilot was asking about, said
// in this controller's own words.
func (m *Module) answering(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, filed contract.FlightPlan) (contract.Outcome, error) {
	turn := questions.Due(&rec.Recorder, state.Asking, input)
	switch turn.Step {
	case answer.NothingOwed:
		return rec.Silent("delivery_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("delivery_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, kept(turn.Text, map[contract.Language]string{turn.Language: turn.Spoken}))
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_delivery_frequency")
	case answer.Prepare, answer.NoReply, answer.OpenNoReply:
		// Worked out below.
	}
	// Worked out now, said on the next activation.
	rec.Add(eventQuestionPrepared, m.prepareAnswer(ctx, state, stateVersion, input, filed, *state.Asking))
	return rec.Silent("delivery_answer_prepared", turn.Timer)
}

// prepareAnswer is the answer to the question the pilot was stood by for: the
// event that records it and what is said.
func (m *Module) prepareAnswer(ctx context.Context, state State, stateVersion uint64, input contract.Input, filed contract.FlightPlan, asked answer.Question) answer.Reply {
	found := m.find(ctx, state, stateVersion, input, filed, asked)
	if found.Elsewhere {
		// Understood, and not a fact this position holds. The reason is the
		// model's prose about what they wanted: recorded, never spoken, and
		// the context for choosing what to tell the pilot to do instead.
		return m.heldElsewhere(ctx, state, stateVersion, input, asked, found.Situation, found.Reason)
	}
	return questions.Report(sentences, input, found, m.report(ctx, state, input, filed, found.Keys))
}

// find is which of the facts here the stood-by question was about.
func (m *Module) find(ctx context.Context, state State, stateVersion uint64, input contract.Input, filed contract.FlightPlan, asked answer.Question) answer.Finding {
	// What else is known about the flight, gathered once: the answer reads
	// the exchanges before this one, and the explanation after "unable"
	// reads those with the aircraft and its plan.
	situation := answer.Situate(ctx, input, asked, m.plans, m.exchanges)
	return questions.Find(ctx, m.model, m.sheet(ctx, state, input, filed), nil, situation, input, asked, stateVersion)
}

// report is what this controller says about the facts that were asked for.
//
// Every value here is looked up again rather than taken from the answer. That
// is the whole of the rule the shared question is shaped around: it chose which
// question was asked, and this decides what is true and how to say it. Nil
// when there is nothing to say about any of them.
func (m *Module) report(ctx context.Context, state State, input contract.Input, filed contract.FlightPlan, keys []string) contract.Words {
	field, issue := m.field(ctx, input)
	levels := issue == ""
	var parts []contract.Words
	for _, key := range keys {
		if said := m.phrase(ctx, state, input, filed, field, levels, key); said != nil {
			parts = append(parts, said)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return then(joined(", ", parts...), ".")
}

// phrase is one fact, said the way this position says it, or nil.
func (m *Module) phrase(ctx context.Context, state State, input contract.Input, filed contract.FlightPlan, field contract.Airport, levels bool, key string) contract.Words {
	clearance := state.Clearance
	switch key {
	case factSquawk:
		if clearance == nil {
			return nil
		}
		return squawkWords(clearance.Squawk)
	case factClearedAltitude:
		if clearance == nil {
			return nil
		}
		assigned := clearance.InitialFt
		if assigned == 0 {
			assigned = clearance.AltitudeFt
		}
		if assigned == 0 {
			return nil
		}
		return line("maintain", "level", levelWords(assigned, levels && field.FlightLevel(float64(assigned)), clearance.Standard))
	case factExpectedAltitude:
		if clearance == nil || clearance.AltitudeFt == 0 || clearance.InitialFt == 0 {
			return nil
		}
		return line("expect", "level", spokenAltitude(clearance.AltitudeFt,
			levels && field.FlightLevel(float64(clearance.AltitudeFt))))
	case factTransitionAltitude:
		if !levels {
			return nil
		}
		if field.TransitionAltitudeFt <= 0 {
			return nil
		}
		return line("fact_transition_altitude", "level", spokenAltitude(int(field.TransitionAltitudeFt), false))
	case factClearanceLimit:
		if clearance == nil || strings.TrimSpace(clearance.Destination) == "" {
			return nil
		}
		return line("fact_clearance_limit", "name", clearance.Destination)
	case factRoute:
		if clearance == nil || strings.TrimSpace(clearance.Route) == "" {
			return nil
		}
		return line("fact_route", "route", clearance.Route)
	case factProcedure:
		if clearance == nil || strings.TrimSpace(clearance.Departure) == "" {
			return nil
		}
		return line("named_departure", "name", spokenProcedure(clearance.Departure))
	case factDepartureFrequency:
		if clearance == nil || clearance.DepartureFrequencyHz == 0 {
			return nil
		}
		return line("fact_departure_frequency", "frequency", frequency(clearance.DepartureFrequencyHz, clearance.Standard))
	case factGroundFrequency:
		channel := m.channelFor(ctx, input, contract.RoleGround)
		if channel == 0 {
			return nil
		}
		return line("fact_ground", "frequency", frequency(channel, m.standard(ctx, input)))
	case factAltimeter:
		return m.pressure(ctx, input)
	case factFieldElevation:
		if field.ElevationFt == 0 {
			return nil
		}
		return line("fact_elevation", "feet", strconv.Itoa(int(field.ElevationFt)))
	case factInformationLetter:
		letter, broadcasting := m.broadcasting(ctx, input)
		if !broadcasting {
			return nil
		}
		return line("fact_information", "letter", spokenLetter(letter))
	case factFiledDestination:
		destination := strings.TrimSpace(filed.Destination)
		if destination == "" {
			return nil
		}
		return line("fact_filed_destination", "identifier", spokenIdentifier(destination))
	case factFiledCruise:
		if filed.CruiseAltitudeFt <= 0 {
			return nil
		}
		return line("fact_filed_level", "level", spokenAltitude(int(filed.CruiseAltitudeFt),
			levels && field.FlightLevel(filed.CruiseAltitudeFt)))
	case factTransponderObserved:
		code := input.World.Ownship.SquawkCode
		if code <= 0 {
			return nil
		}
		return line("fact_squawking", "code", digits(fourDigitCode(code)))
	default:
		// A key this controller offered and cannot say is a bug in the sheet
		// rather than in the answer, and saying nothing is what keeps it from
		// reaching a radio.
		return nil
	}
}

// fourDigitCode is a transponder code as four octal digits. The simulator
// reports 0100 as the integer 100.
func fourDigitCode(code int) string {
	text := strconv.Itoa(code)
	for len(text) < 4 {
		text = "0" + text
	}
	return text
}
