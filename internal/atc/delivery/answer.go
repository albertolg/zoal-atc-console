package delivery

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Answering a transmission this controller heard clearly and cannot place.
//
// A failed provider or a reading the model was unsure of is answered "say
// again". A confident `unknown` is different: the words were clear and the
// request is not on this position's list, so "say again" would only make the
// pilot repeat them.
//
// Delivery lists the facts it holds and the shared question in
// internal/atc/answer chooses from that list. The question returns keys and
// this file looks the values up, so nothing the model wrote reaches a radio.

// timerAnswerDue starts the work on an answer that could not be given within
// the turn that asked for it.
//
// The answering call reasons and can take over a minute, which is too long to
// keep a pilot waiting, and one activation produces at most one transmission.
// The pilot is therefore told to stand by and gets the answer on this timer.
// Its deadline is already past when it is set, so internal/activation fires it
// on its next tick.
const timerAnswerDue = "delivery.answer_due"

// answerTimerID is fixed rather than derived from the turn, because one
// question is answered at a time. A second unplaceable transmission replaces
// the first question, and a timer with the same identity replaces the earlier
// one (activation.Timer.Key).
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

// The facts Delivery can report, as the keys the shared question returns and
// the values are looked up by.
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

// sheet is everything this position can report right now for this flight.
//
// It holds only facts that have a value: anything missing, unresolved or too
// old is left off, so the model cannot choose a fact this controller cannot
// say. An empty sheet means there is nothing to ask about.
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

	// What the pilot filed, offered even when a clearance exists, because a
	// pilot may ask how the two compare.
	offer(factFiledDestination, strings.TrimSpace(filed.Destination))
	if filed.CruiseAltitudeFt > 0 {
		offer(factFiledCruise, strconv.Itoa(int(filed.CruiseAltitudeFt)))
	}

	// Zero means the simulator reported no code, not that it is squawking zero.
	if code := input.World.Ownship.SquawkCode; code > 0 {
		offer(factTransponderObserved, fourDigitCode(code))
	}
	return facts
}

// broadcasting is the current information letter, where the field has one and
// this console can read it. An unreadable ATIS and a field without one both
// report false.
func (m *Module) broadcasting(ctx context.Context, input contract.Input) (string, bool) {
	state, broadcast := m.checkInformation(ctx, input, "")
	switch state {
	case informationCurrent, informationStale, informationMissing:
		return broadcast.Letter, strings.TrimSpace(broadcast.Letter) != ""
	default:
		return "", false
	}
}

// minPlaceableWords is the shortest transmission that can be a request.
// Pleasantries and acknowledgements are judged as such before they get here.
const minPlaceableWords = 3

// unplaced tells the pilot to stand by and records what they said. The answer
// comes from a later activation, which reads the recorded words. Nothing is
// decided or authorized here.
func (m *Module) unplaced(ctx context.Context, rec *recorder, state State, input contract.Input, filed contract.FlightPlan) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if !contract.Repeating(input.Transcript.Text) && len(strings.Fields(answer.Said(input))) < minPlaceableWords {
		// A fragment this short asks nothing and is probably a bad transcription,
		// so the answer is "say again". A transmission that repeats itself is
		// also in doubt, and questions.Place records it as that.
		questions.NotStoodBy(&rec.Recorder, "fragment")
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	category, words, timers := questions.Place(&rec.Recorder, input, sentences, func() int { return len(m.sheet(ctx, state, input, filed)) })
	return rec.speak(input, category, words, timers...)
}

// answering is the second transmission: the answer to the question the pilot
// was stood by for.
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
		// Understood, but not a fact this position holds. The reason is the
		// model's own prose: it is recorded and used to choose what to tell the
		// pilot, never spoken.
		return m.heldElsewhere(ctx, state, stateVersion, input, asked, found.Situation, found.Reason)
	}
	return questions.Report(sentences, input, found, m.report(ctx, state, input, filed, found.Keys))
}

// find is which of the facts here the stood-by question was about.
func (m *Module) find(ctx context.Context, state State, stateVersion uint64, input contract.Input, filed contract.FlightPlan, asked answer.Question) answer.Finding {
	// Gathered once: the answer reads the earlier exchanges, and the explanation
	// after "unable" reads those with the aircraft and its plan.
	situation := answer.Situate(ctx, input, asked, m.plans, m.exchanges)
	return questions.Find(ctx, m.model, m.sheet(ctx, state, input, filed), nil, situation, input, asked, stateVersion)
}

// report is what this controller says about the facts that were asked for, or
// nil when there is nothing to say about any of them. Every value is looked up
// again here rather than taken from the model's answer.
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
		// Reached only if the sheet offers a key with no phrase here. Silence
		// keeps an unknown key off the radio.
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
