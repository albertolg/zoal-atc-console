package oceanic

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Oceanic does when somebody talks to it.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "oceanic_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_oceanic_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Oceanic does with a call it has to understand: read, put on
// record, and answered by what it was.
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
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt rather than one this position has
		// no act for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction.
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
		return m.report(rec, state, input, judged)

	case intentLevelRequest:
		return m.assign(ctx, rec, state, input, judged)

	case intentReadback:
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentOffProcedure, intentUnknown:
		// Heard perfectly, and on no procedural list. "Say again" is false
		// here rather than merely unhelpful — it tells the pilot the words did
		// not arrive — so they are stood by and answered from what this
		// position holds.
		return m.unplaced(rec, state, input)

	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and puts on record what was made of it, a judgement
// that failed included.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission that has reached this position is the thing to
	// answer now, and the older question is retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	rec.Add(eventPilotTurnObserved, heard.Observed(intentUnknown, judgeErr))
	return heard, judgeErr
}

// report is the ordinary transmission on an oceanic frequency, and the whole of
// what a procedural controller knows between one report and the next.
//
// There is one thing this console can do with it that a real oceanic controller
// cannot: check it. The simulator reports where the aircraft actually is, so a
// level that does not match the level the pilot just read out is worth asking
// about once — which is altitude verification, done from the one source of
// truth an ocean does not otherwise provide.
func (*Module) report(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	reported, given := requestedLevel(judged.Slot("altitude_ft"))
	nextFix := judged.Slot("next_fix")
	rec.Add(eventPositionReported, positionReported{AltitudeFt: reported, NextFix: nextFix})

	// Every oceanic level is a flight level, so the readout is the pressure
	// altitude where the aircraft sends one.
	observed := input.World.Ownship.ReadoutFt(true)
	if given && observed > 0 && !state.AltitudeQueried &&
		math.Abs(float64(reported)-observed) > verifyToleranceFt {
		rec.Add(eventAltitudeQueried, altitudeQueried{
			ReportedFt: reported, ObservedFt: int(observed),
		})
		return rec.speak(input, contract.CategoryInstruction,
			verifyLevelWords(callsign, int(observed)))
	}
	return rec.speak(input, contract.CategoryAdvisory,
		reportAcknowledgedWords(callsign, nextFix))
}

// assign is a pilot asking for a level.
//
// The published area decides it, the same way it decides one for a centre: a
// level in somebody else's airspace is theirs to give. What this position does
// not do is separate anybody, which is why every level it issues is one the
// pilot asked for and none of them is a decision about two aircraft at once.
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

	level := Level{ID: input.TransmissionID(), AltitudeFt: requested}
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
