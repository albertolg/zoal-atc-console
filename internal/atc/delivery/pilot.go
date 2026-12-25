package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Delivery does when somebody talks to it.
//
// The model reads the transmission; everything after that is deterministic. No
// value from the judgement is used without resolving it against the dataset or
// against what Delivery already said.
func (m *Module) handlePilot(ctx context.Context, state State, filed contract.FlightPlan, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// After the handoff, a transmission naming the new channel is the pilot
	// reading it back on their way out, not a call to answer.
	if state.HandedToGround && input.Transcript != nil && saysGroundBack(state, input) {
		return contract.Outcome{NoActionReason: "delivery_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_delivery_frequency"}, nil
	}
	// A pilot who asks for "contact Ground" again gets the same instruction
	// again (Pilot/Controller Glossary, SAY AGAIN; ICAO Annex 10 Vol II
	// 5.2.1.5). It goes through handToGround so the state records the handoff
	// and the cockpit is offered the frequency.
	if input.Transcript.SayAgain() && state.handoffOwed() {
		return m.handToGround(ctx, &recorder{}, input, *state.Clearance, false)
	}
	// A question asked by button names its fact, so it is answered before
	// anything is judged. A readback still owed stays owed.
	if said, asked := m.pressedQuestion(ctx, state, input, filed); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, filed, stateVersion, input)
}

// called is what Delivery does with a call it has to understand: read it,
// record it, and answer it by its intent.
func (m *Module) called(ctx context.Context, state State, filed contract.FlightPlan, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, filed, stateVersion, input)
	if judgeErr != nil {
		// A model that failed, timed out or answered with something unreadable
		// produces "say again", never a guess.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	callsign := input.Flight.Callsign
	if heard.Doubted {
		// The model was not sure of its reading, so the transmission is in doubt.
		// It is not passed to the answering question, which is only for clear
		// words with no matching intent.
		rec.Add(eventPoorlyHeard, poorlyHeard{
			Intent: string(interpreted), Confidence: heard.Unsure,
		})
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	if needsGoodCapture(interpreted) && !heardWellEnough(input) {
		// The model may be sure about words the transcriber was not. That is not
		// enough to issue a clearance or accept a readback.
		rec.Add(eventPoorlyHeard, poorlyHeard{
			Intent: string(interpreted), Confidence: input.Transcript.Confidence,
		})
		return rec.speak(input, contract.CategorySayAgain, notReadableWords(callsign))
	}
	if needsSettledIdentity(interpreted) {
		if settled, claimed := spokenIdentityMatches(m.telephony, input, judged); !settled {
			// The pilot's callsign and the flight's disagree. Nothing is issued or
			// accepted until they match.
			rec.Add(eventIdentityUnsettled, identityUnsettled{
				Claimed: claimed, Known: input.Flight.Callsign, Intent: string(interpreted),
			})
			return rec.speak(input, contract.CategorySayAgain,
				verifyCallsignWords(callsign, claimed))
		}
	}
	if heard.ambiguous != "" {
		// IFR and VFR were both requested, and only the pilot can say which.
		rec.Add(eventRequestAmbiguous, requestAmbiguous{Reason: heard.ambiguous, Heard: heard.everything()})
		return rec.speak(input, contract.CategorySayAgain, sayWhichRulesWords(callsign))
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		// Distress has the right of way over all other air traffic (7110.65BB
		// 2-1-4 a).
		return m.emergency(rec, state, input, judged)

	case intentRadioCheck:
		// Answered even when the audio is poor, because that is what the pilot is
		// asking about.
		m.establishContact(rec, state, input)
		return rec.speak(input, contract.CategoryAdvisory,
			radioCheckWords(callsign, readability(input)))

	case intentContact:
		m.establishContact(rec, state, input)
		return rec.speak(input, contract.CategoryAdvisory, goAheadWords(callsign))

	case intentClearanceRequest:
		m.establishContact(rec, state, input)
		if wanted, named := departureWanted(heard); named {
			// "IFR to Tahoe, request the SFO five" is a clearance request that
			// names a departure.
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
			// Special VFR is authority to operate in a control zone, which is
			// Tower's. It must not be answered with a squawk code.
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
		// The words were clear but match nothing on this position's list, so "say
		// again" would be wrong. Doubtful readings were handled above. The
		// capture gate there skips these intents, so it is checked here.
		if !heardWellEnough(input) {
			rec.Add(eventPoorlyHeard, poorlyHeard{
				Intent: string(interpreted), Confidence: input.Transcript.Confidence,
			})
			return rec.speak(input, contract.CategorySayAgain, notReadableWords(callsign))
		}
		m.establishContact(rec, state, input)
		return m.unplaced(ctx, rec, state, input, filed)

	default:
		// Unreachable, because the gate refuses undefined intents. Kept as a safe
		// outcome.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and records what was made of it, including a
// judgement that failed.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission replaces the question still being worked on.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	turn := heard.Observed(intentUnknown, judgeErr)
	rec.Add(eventPilotTurnObserved, pilotTurnObserved{
		Intent: turn.Intent, JudgementIssue: turn.JudgementIssue, Also: turn.Also,
		At: input.Since(), PlanFingerprint: planFingerprint(filed),
	})
	return heard, judgeErr
}
