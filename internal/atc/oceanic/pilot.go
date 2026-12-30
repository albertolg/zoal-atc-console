package oceanic

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Oceanic does when somebody talks to it.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. Once this position has
	// sent the aircraft on, a transmission naming another channel is the pilot
	// reading it back, and an answer would hold them on this frequency.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "oceanic_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_oceanic_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now, before
	// anything is judged. A readback still owed is still owed afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Oceanic does with a call it has to understand: read it, record
// it, and answer it by what it was.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	callsign := input.Flight.Callsign
	if heard.Doubted {
		// A reading the model was not sure of is a transmission in doubt, so it
		// is said again rather than reasoned over.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		return m.emergency(rec, state, input, judged)

	case intentLandingRequest:
		if state.Emergency != nil {
			return rec.speak(input, contract.CategoryEmergencyAssistance,
				address(input.Flight.Callsign, emergencyRoger(*state.Emergency, "")))
		}
		return m.unplaced(rec, state, input)

	case intentRadioCheck:
		return rec.speak(input, contract.CategoryAdvisory, radioCheckWords(callsign))

	case intentPositionReport:
		if asked, asking := reportAsking(state, input, heard, judged); asking {
			// The report and the level asked with it are answered in one
			// transmission: "roger, position report received, climb and
			// maintain flight level three seven zero". Answered as the report
			// alone, the pilot had to ask again.
			rec.Add(eventPositionReported, positionReported{
				AltitudeFt: reportedLevel(judged), NextFix: judged.Slot("next_fix"),
			})
			rec.acknowledging = reportAcknowledgedWords(callsign, judged.Slot("next_fix"))
			return m.assign(ctx, rec, state, input, asked)
		}
		return m.report(rec, state, input, judged)

	case intentLevelRequest:
		return m.assign(ctx, rec, state, input, judged)

	case intentReadback:
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentOffProcedure, intentUnknown:
		// Heard clearly, but on no procedural list. "Say again" would tell the
		// pilot the words did not arrive, so they are stood by and answered
		// from what this position holds.
		return m.unplaced(rec, state, input)

	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and puts on record what was made of it, a judgement
// that failed included.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission is the one to answer now, and the older question is
	// retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	rec.Add(eventPilotTurnObserved, heard.Observed(intentUnknown, judgeErr))
	return heard, judgeErr
}

// report acknowledges a position report. A reported level that does not match
// the altitude the simulator reports is asked about once.
func (*Module) report(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	reported := reportedLevel(judged)
	nextFix := judged.Slot("next_fix")
	rec.Add(eventPositionReported, positionReported{AltitudeFt: reported, NextFix: nextFix})

	// Every oceanic level is a flight level, so the readout is the pressure
	// altitude where the aircraft sends one.
	observed := input.World.Ownship.ReadoutFt(true)
	if levelToVerify(state, input, judged) {
		rec.Add(eventAltitudeQueried, altitudeQueried{
			ReportedFt: reported, ObservedFt: int(observed),
		})
		return rec.speak(input, contract.CategoryInstruction,
			verifyLevelWords(callsign, int(observed)))
	}
	return rec.speak(input, contract.CategoryAdvisory,
		reportAcknowledgedWords(callsign, nextFix))
}

// levelToVerify is a reported level that does not match the altitude the
// simulator reports, not yet asked about.
func levelToVerify(state State, input contract.Input, judged judgement) bool {
	reported, given := requestedLevel(judged.Slot("altitude_ft"))
	observed := input.World.Ownship.ReadoutFt(true)
	return given && observed > 0 && !state.AltitudeQueried &&
		math.Abs(float64(reported)-observed) > verifyToleranceFt
}

// reportedLevel is the level a position report gave, or zero.
func reportedLevel(judged judgement) int {
	reported, _ := requestedLevel(judged.Slot("altitude_ft"))
	return reported
}

// reportAsking is the level request said with a position report, where both
// are answered together: the request names its level, and the reported level
// is not one to ask about first. A level is given against the level the
// aircraft reports, so a report in doubt is settled before anything is given.
func reportAsking(state State, input contract.Input, heard hearing, report judgement) (judgement, bool) {
	if levelToVerify(state, input, report) {
		return judgement{}, false
	}
	for _, other := range heard.Others {
		if other.Intent != intentLevelRequest {
			continue
		}
		if _, named := requestedLevel(other.Slot("altitude_ft")); named {
			return other, true
		}
	}
	return judgement{}, false
}

// assign answers a pilot asking for a level. The published area decides it: a
// level in another position's airspace is theirs to give. This position
// separates nobody, so it issues only levels a pilot asked for.
func (m *Module) assign(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	requested, given := requestedLevel(judged.Slot("altitude_ft"))
	if !given {
		return rec.speak(input, contract.CategoryAdvisory, sayLevelWords(callsign))
	}
	if standing := state.Assigned; standing != nil && standing.AltitudeFt == requested {
		return rec.instruct(input, contract.CategoryInstruction, standing.words(), standing.elements(input),
			readbacks.Arm(standing.ID, input.Since()))
	}
	if next, elsewhere := m.elsewhere(ctx, input, requested); elsewhere {
		rec.Add(eventLevelRefused, levelRefused{
			AltitudeFt: requested, Reason: "outside_this_area",
		})
		return rec.speak(input, contract.CategoryAdvisory, unableLevelWords(callsign, next))
	}

	level := Level{ID: input.TransmissionID(), AltitudeFt: requested, At: input.Since()}
	said := levelWords(callsign, requested,
		float64(requested) > input.World.Ownship.AltitudeFtMSL, input.Station.Standard())
	level.Text, level.Said = said.In(contract.LanguageEnglish), everyLanguage(said)
	rec.Add(eventLevelIssued, levelIssued{Level: level})
	return rec.instruct(input, contract.CategoryInstruction, level.words(), level.elements(input),
		readbacks.Arm(level.ID, input.Since()))
}

func (m *Module) elsewhere(ctx context.Context, input contract.Input, altitudeFt int) (string, bool) {
	here, hereKnown := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	there, thereKnown := m.owner(ctx, input, float64(altitudeFt))
	if !hereKnown || !thereKnown || there.ID == here.ID {
		return "", false
	}
	return spokenPosition(there), true
}
