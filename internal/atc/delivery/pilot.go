package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Delivery does when somebody talks to it.
//
// The model reads the transmission; everything after that is deterministic.
// Nothing below takes a value from the judgement without resolving it against
// the dataset or against what Delivery itself already said.
func (m *Module) handlePilot(ctx context.Context, state State, filed contract.FlightPlan, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
	if state.HandedToGround && input.Transcript != nil && saysGroundBack(state, input) {
		return contract.Outcome{NoActionReason: "delivery_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_delivery_frequency"}, nil
	}
	// "Say again" from a pilot who never heard "contact Ground" is the
	// handoff again, not a recital of it. A transmission repeated is the
	// same instruction (Pilot/Controller Glossary, SAY AGAIN; ICAO Annex 10
	// Vol II 5.2.1.5), and the controller who repeats "contact Ground" has
	// sent the aircraft to Ground — so the record says so, and the cockpit is
	// offered the frequency, which a recital left the pilot to find by hand.
	if input.Transcript.SayAgain() && state.handoffOwed() {
		return m.handToGround(ctx, &recorder{}, input, *state.Clearance, false)
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input, filed); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, filed, stateVersion, input)
}

// called is what Delivery does with a call it has to understand: read, put on
// record, and answered by what it was.
func (m *Module) called(ctx context.Context, state State, filed contract.FlightPlan, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, filed, stateVersion, input)
	if judgeErr != nil {
		// A model that failed, timed out or answered with something Delivery
		// cannot parse produces the one safe thing a controller can say. It
		// never produces a guess at what the pilot wanted.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	callsign := input.Flight.Callsign
	if heard.Doubted {
		// The model read something and was not sure enough of it to be acted
		// on. That is a transmission in doubt rather than one this position has
		// no intent for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction, and the pilot is
		// asked to say it again instead.
		rec.Add(eventPoorlyHeard, poorlyHeard{
			Intent: string(interpreted), Confidence: heard.Unsure,
		})
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	if needsGoodCapture(interpreted) && !heardWellEnough(input) {
		// The model is sure about words the transcriber was not. Whatever this
		// was, it is not evidence enough to clear anybody or to accept a
		// clearance back, so the pilot is asked to say it again.
		rec.Add(eventPoorlyHeard, poorlyHeard{
			Intent: string(interpreted), Confidence: input.Transcript.Confidence,
		})
		return rec.speak(input, contract.CategorySayAgain, notReadableWords(callsign))
	}
	if needsSettledIdentity(interpreted) {
		if settled, claimed := spokenIdentityMatches(m.telephony, input, judged); !settled {
			// The voice and the flight disagree about who this is. The model
			// heard a name; it does not get to decide the name is right, and
			// nothing is issued or accepted until the two agree.
			rec.Add(eventIdentityUnsettled, identityUnsettled{
				Claimed: claimed, Known: input.Flight.Callsign, Intent: string(interpreted),
			})
			return rec.speak(input, contract.CategorySayAgain,
				verifyCallsignWords(callsign, claimed))
		}
	}
	if heard.ambiguous != "" {
		// Two things this controller must not choose between. Asking is the
		// whole of the correct behavior: picking one would be deciding which
		// rules this flight leaves under on the pilot's behalf.
		rec.Add(eventRequestAmbiguous, requestAmbiguous{Reason: heard.ambiguous, Heard: heard.everything()})
		return rec.speak(input, contract.CategorySayAgain, sayWhichRulesWords(callsign))
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		// Before anything else this controller might have been doing. An
		// aircraft in distress has the right of way over all other air traffic
		// (7110.65BB 2-1-4 a), and a clearance is not what somebody with smoke
		// in the cockpit needs from the next thing they hear.
		return m.emergency(rec, state, input, judged)

	case intentRadioCheck:
		// Answered from what the transcriber actually reported rather than from
		// a five nobody measured, and answered whatever that turns out to be: a
		// pilot whose audio is poor is exactly who is asking.
		m.establishContact(rec, state, input)
		return rec.speak(input, contract.CategoryAdvisory,
			radioCheckWords(callsign, readability(input)))

	case intentContact:
		m.establishContact(rec, state, input)
		return rec.speak(input, contract.CategoryAdvisory, goAheadWords(callsign))

	case intentClearanceRequest:
		m.establishContact(rec, state, input)
		if wanted, named := departureWanted(heard); named {
			// "IFR to Tahoe, request the SFO five": a clearance, and how they
			// would like to leave.
			return m.departureRequested(ctx, rec, state, filed, input, judged, wanted, true)
		}
		return m.clear(ctx, rec, state, filed, input, judged, RulesIFR)

	case intentDepartureRequest:
		m.establishContact(rec, state, input)
		wanted, _ := departureWanted(heard)
		return m.departureRequested(ctx, rec, state, filed, input, judged, wanted, false)

	case intentVFRRequest:
		m.establishContact(rec, state, input)
		if vfrKind(judged) == VFRSpecial {
			// Special VFR is authority to operate in a control zone in less
			// than visual conditions, and the control zone is Tower's. This
			// position cannot grant it under any profile, and the one thing it
			// must not do is quietly answer with a squawk code.
			return m.specialVFR(ctx, rec, input)
		}
		return m.clear(ctx, rec, state, filed, input, judged, RulesVFR)

	case intentClearanceDetail:
		m.establishContact(rec, state, input)
		return m.detail(ctx, rec, state, filed, input, judged)

	case intentCancel:
		return m.cancelled(rec, state, input)

	case intentUnable:
		return m.refused(rec, state, input, judged)

	case intentQuestion:
		m.establishContact(rec, state, input)
		return m.question(ctx, rec, state, input, judged)

	case intentAcknowledgement:
		return m.acknowledged(rec)

	case intentOtherRole:
		m.establishContact(rec, state, input)
		return m.elsewhere(ctx, rec, input)

	case intentReadback:
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentSquawkReport:
		return m.squawkReport(ctx, rec, state, input, judged)

	case intentOffProcedure, intentUnknown:
		// The model heard the words and what they asked is not on this seat's
		// list. That is the one case in this switch where "say again" is false
		// rather than merely unhelpful, and D49 is the whole of why: it tells
		// the pilot the words did not arrive, so they repeat them and hear it
		// again.
		//
		// A transmission the transcriber could barely read does not reach here
		// — the words genuinely did not arrive then, and that is a say again
		// like any other. Nor does a reading the model was unsure of: both are
		// checked above.
		if !heardWellEnough(input) {
			rec.Add(eventPoorlyHeard, poorlyHeard{
				Intent: string(interpreted), Confidence: input.Transcript.Confidence,
			})
			return rec.speak(input, contract.CategorySayAgain, notReadableWords(callsign))
		}
		m.establishContact(rec, state, input)
		return m.unplaced(ctx, rec, state, input, filed)

	default:
		// An intent nobody defined, which the gate already refuses before it
		// reaches here. Kept as the safe outcome for a branch that should be
		// unreachable.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and puts on record what was made of it, a judgement
// that failed included.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission that has reached this position is the thing to
	// answer now, and the older question is retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	turn := heard.Observed(intentUnknown, judgeErr)
	rec.Add(eventPilotTurnObserved, pilotTurnObserved{
		Intent: turn.Intent, JudgementIssue: turn.JudgementIssue, Also: turn.Also,
		At: input.Since(), PlanFingerprint: planFingerprint(filed),
	})
	return heard, judgeErr
}
