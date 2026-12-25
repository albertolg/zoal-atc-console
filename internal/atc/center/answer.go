package center

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Answering a transmission that was understood but is on no procedural list.
//
// "Say again" would tell the pilot the words did not arrive, so they would only
// repeat them. Instead the pilot is told to stand by while this position works
// out which of its facts was asked for. The design is recorded in
// docs/delivery.md.
//
// A failed provider, a reading below the confidence gate and audio the
// transcriber could barely read are still "say again": nothing should be
// reasoned from a reading that is itself in doubt.
//
// Center names no next frequency here. Which sector or facility owns the sky
// ahead is decided at the handoff, from the published boundary.
//
// The model chooses only which question was asked. The values are looked up
// here afterwards, by key, so nothing it wrote reaches a radio.

// timerAnswerDue asks this controller to find the answer it could not give
// inside the turn. Its deadline is already past when it is set: the answering
// call takes tens of seconds where a judge takes under three, and one
// activation produces at most one transmission, so the wait is spent after
// "stand by" has been said.
const timerAnswerDue = "center.answer_due"

// answerTimerID is fixed, so a second unplaceable transmission replaces the
// question rather than queueing behind it.
const answerTimerID = "center:answer"

// questions is this position's stand-by bookkeeping, under its own event and
// timer names. What is offered, and what a pilot hears, stay below.
var questions = answer.Desk{
	Role:     contract.RoleCenter,
	Unplaced: eventTurnUnplaced, Prepared: eventQuestionPrepared,
	Deferred: eventQuestionDeferred, Retired: eventQuestionRetired,
	Inquired: eventQuestionInquired, LookedUp: eventQuestionLookedUp, Waiting: eventQuestionWaiting,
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
	factAssignedLevel    = "assigned_level_ft"
	factRadarIdentified  = "radar_identified"
	factObservedAltitude = "observed_altitude_ft"
	factArrivalField     = "arrival_field"
	// factExpectedArrival is the arrival the aircraft filed into its
	// destination, before this position has cleared it, for a pilot asking
	// early which arrival to brief.
	factExpectedArrival = "expected_arrival"
	// factLandingRunway is the runway at the destination, which is not this
	// position's to give. Approach assigns it and the field's ATIS broadcasts
	// the one in use (FAA JO 7110.65 4-7-10), so what Center reports is where
	// the pilot gets it. It is on the sheet so that a question about the runway
	// is recognised and referred, rather than answered "unable" or asked for
	// again.
	factLandingRunway = "landing_runway"
	// factFlightPlan is the clearance on the strip: where to, the route it was
	// cleared by and the level requested.
	factFlightPlan = "flight_plan"
	// factDestinationWeather is the latest observation at the field the
	// aircraft is going to.
	factDestinationWeather = "destination_weather"
)

// sheet is everything this position can report, right now, for this flight.
//
// A key offered with nothing behind it invites a question that cannot be
// answered, so an element that was never issued and a source this console
// cannot read are left off.
func (m *Module) sheet(ctx context.Context, state State, input contract.Input) []answer.Fact {
	var facts []answer.Fact
	offer := func(key, detail string) {
		if strings.TrimSpace(detail) == "" {
			return
		}
		facts = append(facts, answer.Fact{Key: key, Detail: detail})
	}

	if assigned := m.assignedAltitude(ctx, state, input); assigned > 0 {
		offer(factAssignedLevel, strconv.Itoa(assigned))
	}
	if state.Identified {
		offer(factRadarIdentified, "radar contact")
	}
	if altitude := int(input.World.Ownship.AltitudeFtMSL); altitude > 0 {
		offer(factObservedAltitude, strconv.Itoa(altitude))
	}
	offer(factArrivalField, state.Arrival)
	if who, field := m.runwayFrom(ctx, input); who != "" {
		detail := "not assigned by this position: " + who +
			" assigns it and the " + field + " ATIS broadcasts the runway in use"
		// Where Center can find the runway out, the fact says so. Otherwise the
		// model reads "not assigned by this position" as "unable" and does not
		// use the lookups.
		if m.atis != nil || m.stations != nil {
			detail += "; which runway is in use can be found with the " + lookupATIS + " or " + lookupAsk + " lookups"
		}
		offer(factLandingRunway, detail)
	}
	if strip, onFile := m.filedPlan(ctx, input); onFile {
		detail := "on file: cleared to " + strip.DestinationICAO
		if strip.Route != "" {
			detail += " via " + strip.Route
		}
		if level := requestedLevel(strip); level > 0 {
			detail += ", requested level " + strconv.Itoa(level) + " ft"
		}
		offer(factFlightPlan, detail)
	}
	if state.Arrival == "" {
		if procedure, _, filed := m.arrival(ctx, input); filed {
			offer(factExpectedArrival, procedure.Ident)
		}
	}
	if field, observation, observed := m.destinationWeather(ctx, input); observed {
		offer(factDestinationWeather, weatherDetail(field, observation))
	}
	return facts
}

// unplaced is the first of the two transmissions: the pilot is told to stand
// by, and this controller goes to find out what they wanted.
func (m *Module) unplaced(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.Emergency != nil {
		// An aircraft in an emergency is not told to stand by.
		return emergencyIntentions(rec, input)
	}
	category, words, timers := questions.Place(&rec.Recorder, input, sentences, func() int { return len(m.sheet(ctx, state, input)) + len(m.lookups(ctx, input)) })
	return rec.speak(input, category, words, timers...)
}

// answering is the second transmission: what the pilot was asking about, said
// in this controller's own words.
func (m *Module) answering(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	turn := questions.Due(&rec.Recorder, state.Asking, input)
	switch turn.Step {
	case answer.NothingOwed:
		return rec.Silent("center_no_question_outstanding")
	case answer.WaitOnce:
		return rec.Silent("center_answer_deferred", turn.Timer)
	case answer.Say:
		return rec.speak(input, contract.CategoryAdvisory, turn.Words())
	case answer.Unreachable:
		return rec.Silent("aircraft_not_addressable_on_center_frequency")
	case answer.NoReply:
		// The position phoned on the pilot's behalf never answered.
		rec.Add(eventQuestionPrepared, m.withoutReply(ctx, state, input, *state.Asking.Inquiry))
		return rec.Silent("center_inquiry_unanswered", turn.Timer)
	case answer.OpenNoReply:
		// The open tier's call never answered: carry on without it.
		resumed := questions.ResumeOpen(ctx, m.model, m.tools(ctx, state, input), *state.Asking.Open, "", false)
		return m.openStep(ctx, rec, state, input, *state.Asking, resumed)
	case answer.Prepare:
		// Worked out now and said on the next activation, unless another
		// position has to be asked first.
	}
	reply, waiting := m.prepareAnswer(ctx, state, stateVersion, input, *state.Asking)
	if waiting != nil && waiting.open != nil {
		return m.waitOn(ctx, rec, state, input, *state.Asking, *waiting.open)
	}
	if waiting != nil {
		rec.Coordination = append(rec.Coordination, contract.Inquire(contract.RoleCenter, waiting.to,
			contract.Inquiry{ID: waiting.ID, Topic: waiting.Topic}))
		return rec.Silent("center_inquiry_sent", questions.Inquire(&rec.Recorder, input, waiting.Inquiring))
	}
	rec.Add(eventQuestionPrepared, reply)
	return rec.Silent("center_answer_prepared", turn.Timer)
}

// prepareAnswer works out the answer to the question the pilot is standing by
// for, or the question to put to another position first.
func (m *Module) prepareAnswer(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) (answer.Reply, *outgoing) {
	found := m.find(ctx, state, stateVersion, input, asked)
	if found.Elsewhere {
		// Understood, and not a fact this position holds. The reason is the
		// model's prose: recorded, never spoken, and the context for choosing
		// what to tell the pilot to do instead.
		return m.heldElsewhere(ctx, state, stateVersion, input, asked, found.Situation, found.Reason)
	}
	if waiting, phoning := m.inquiring(ctx, input, found); phoning {
		return answer.Reply{}, waiting
	}
	return questions.Report(sentences, input, found, m.report(ctx, state, input, found.Keys, found.Calls)), nil
}

// find is which of the facts here the stood-by question was about.
func (m *Module) find(ctx context.Context, state State, stateVersion uint64, input contract.Input, asked answer.Question) answer.Finding {
	// The answer reads the exchanges before this one, and the explanation after
	// "unable" also reads the aircraft and its plan, so both are gathered once
	// here.
	situation := answer.Situate(ctx, input, asked, m.plans, m.exchanges)
	return questions.Find(ctx, m.model, m.sheet(ctx, state, input), m.lookups(ctx, input), situation, input, asked, stateVersion)
}

// report is what this controller says about the facts that were asked for.
// Every value is looked up again rather than taken from the answer.
func (m *Module) report(ctx context.Context, state State, input contract.Input, keys []string, calls []answer.Call) contract.Words {
	var parts []contract.Words
	for _, key := range keys {
		if said := m.phrase(ctx, state, input, key); said != nil {
			parts = append(parts, said)
		}
	}
	for _, call := range calls {
		if said := m.lookedUp(ctx, input, call); said != nil {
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
	case factAssignedLevel:
		if state.DescendVia && state.Arrival != "" {
			said := line("descend_via_arrival", "procedure", spokenProcedure(state.Arrival))
			if state.DescendViaLanding != "" {
				said = joined(", ", said, landingSaid(state.DescendViaLanding))
			}
			return said
		}
		assigned := m.assignedAltitude(ctx, state, input)
		if assigned <= 0 {
			return nil
		}
		return assignWords(verbMaintain, assigned, input.Station.Standard())
	case factRadarIdentified:
		if !state.Identified {
			return nil
		}
		if input.Station.Standard().ICAOFamily() {
			return line("fact_identified")
		}
		return line("fact_radar_contact")
	case factObservedAltitude:
		altitude := int(input.World.Ownship.AltitudeFtMSL)
		if altitude <= 0 {
			return nil
		}
		return line("fact_show_you_at", "level", spokenAltitude(altitude))
	case factArrivalField:
		if strings.TrimSpace(state.Arrival) == "" {
			return nil
		}
		return line("fact_cleared_via", "procedure", spokenProcedure(state.Arrival))
	case factExpectedArrival:
		if state.Arrival != "" {
			return nil
		}
		procedure, _, filed := m.arrival(ctx, input)
		if !filed {
			return nil
		}
		return line("fact_expect_arrival", "procedure", spokenProcedure(procedure.Ident))
	case factFlightPlan:
		strip, onFile := m.filedPlan(ctx, input)
		if !onFile {
			return nil
		}
		said := line("fact_flight_plan", "destination", destinationWords(strip))
		if strip.Route != "" {
			said = line("fact_flight_plan_filed", "destination", destinationWords(strip))
		}
		if level := requestedLevel(strip); level > 0 {
			said = joined(", ", said, line("fact_requested", "level", spokenAltitude(level)))
		}
		return said
	case factDestinationWeather:
		field, observation, observed := m.destinationWeather(ctx, input)
		if !observed {
			return nil
		}
		return weatherWords(m.fieldWords(ctx, field), observation, input.Station.Standard())
	case factLandingRunway:
		who, _ := m.runwayFrom(ctx, input)
		if who == "" {
			return nil
		}
		return line("fact_runway_from", "position", who)
	default:
		// A key this controller offered and cannot say is a bug in the sheet
		// rather than in the answer, and saying nothing keeps it off the radio.
		return nil
	}
}

// runwayFrom is who gives this aircraft its landing runway, the approach
// control its destination publishes, said the way a pilot would call it, and
// the destination's identifier. Both are empty where the strip names no
// destination or the field publishes no approach position.
func (m *Module) runwayFrom(ctx context.Context, input contract.Input) (string, string) {
	if m.strips == nil || m.stations == nil {
		return "", ""
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !onTheBoard || strip.DestinationICAO == "" {
		return "", ""
	}
	approach, found := m.published(ctx, strip.DestinationICAO, contract.RoleApproach, input.World.Ownship)
	if !found {
		return "", ""
	}
	return spokenPosition(m.calledAs(ctx, approach)), strip.DestinationICAO
}

// filedPlan is the IFR clearance on the strip, when there is one with a
// clearance limit to report.
func (m *Module) filedPlan(ctx context.Context, input contract.Input) (contract.Strip, bool) {
	if m.strips == nil {
		return contract.Strip{}, false
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !onTheBoard || !strip.IFR || strip.DestinationICAO == "" {
		return contract.Strip{}, false
	}
	return strip, true
}

// requestedLevel is the level the flight is working toward: the cruise level
// it asked for where that is above the one it was assigned.
func requestedLevel(strip contract.Strip) int {
	return max(strip.CruiseAltitudeFt, strip.AltitudeFt)
}

// destinationWords is the clearance limit as Delivery says it: the field's
// published name, or its identifier spelled.
func destinationWords(strip contract.Strip) contract.Words {
	if name := strings.TrimSpace(strip.Destination); name != "" {
		return line("airport", "name", name)
	}
	return line("airport", "name", spelled(strip.DestinationICAO))
}

// spelled is an identifier said a character at a time, its digits in the
// language asked for.
func spelled(ident string) contract.Words {
	return func(language contract.Language) string {
		var words []string
		for _, char := range strings.ToUpper(ident) {
			switch {
			case char >= 'A' && char <= 'Z':
				words = append(words, contract.SpellOut(string(char)))
			case char >= '0' && char <= '9':
				words = append(words, language.DigitWord(char))
			}
		}
		return strings.Join(words, " ")
	}
}
