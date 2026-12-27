package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Tower does when somebody talks to it. The model reads the
// transmission; everything after that is deterministic. A value from the
// judgement is resolved against the field diagram or against what Tower already
// said before it is used, and no clearance reaches a radio before its runway
// has been taken.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and answering it would hold the pilot on a frequency
	// they were told to leave.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "tower_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_tower_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered before
	// anything is judged. A readback still owed is still owed afterwards.
	//
	// "Say again" for a runway clearance the pilot never heard is not answered
	// here. Its runway was given back and may be somebody else's by now, so it
	// is decided again and the runway taken before anybody is cleared onto it
	// (FAA JO 7110.65 3-9-6, 3-10-3).
	said, asked := m.pressedQuestion(ctx, state, input)
	if _, unheard := requestedAgain(state, input); asked && !unheard {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called judges a call, records what was heard, and answers it by its intent.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		// A model that failed, timed out or answered with something Tower
		// cannot parse is answered "say again", never with a guess at what the
		// pilot wanted.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	if judged.Slot("runway") != "" {
		if surface, issue := m.field(ctx, input); issue == "" {
			judged.Slots.CurrentRunway(surface, "runway")
		}
	}
	callsign := input.Flight.Callsign
	if groundHasIt(state, input) && heard.forGround() {
		rec.callForGround(input)
		return rec.Silent("tower_call_given_to_ground")
	}
	if state.HandedTo != "" && (heard.Doubted || interpreted == intentReadback ||
		interpreted == intentOffProcedure || interpreted == intentUnknown) {
		// Handed on, and what came back is a goodbye, a garbled readback of the
		// new frequency, or nothing this position can place. Answering it would
		// keep the aircraft here.
		return rec.Silent("tower_handed_on")
	}
	if heard.Doubted {
		// The reading is in doubt, which is not the same as a clear
		// transmission this position has no act for, so it is not passed to the
		// answering model.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	if interpreted == intentDistress || interpreted == intentUrgency {
		// Checked before where the aircraft should be: a mayday is answered on
		// whatever frequency it is called, including by a departure this
		// position has already sent on.
		return m.emergency(ctx, rec, state, input, judged)
	}
	if outcome, taken, err := m.terrainAnswered(ctx, rec, state, stateVersion, input, interpreted); taken || err != nil {
		return outcome, err
	}
	if contract.Role(state.HandedTo).Radar() && !input.World.Ownship.OnGround {
		// Sent to a radar position and still calling here, so it has the wrong
		// frequency and is told the right one again. It must not be read as an
		// arrival.
		if state.Handoff != "" {
			return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid), state.handoffElements())
		}
		channel, _ := m.channelFor(ctx, input, contract.RoleDeparture)
		return rec.instruct(input, contract.CategoryInstruction,
			handOnWords(callsign, positionName(contract.RoleDeparture), channel, input.Station.FrequencyHz, m.standard(ctx, input)),
			contract.ContactElements(string(contract.RoleDeparture), channel, input.Station.FrequencyHz))
	}

	if crossing := state.Crossing; (crossing.takenBack() || crossing.heldUncleared()) &&
		input.World.Ownship.OnGround && (interpreted == intentReadback || wantsToCross(interpreted)) {
		if out, gone, err := m.calledFromAcross(ctx, rec, state, input, judged); gone || err != nil {
			return out, err
		}
	}
	if crossing := state.Crossing; crossing != nil && crossing.Cancelled.awaited() != "" &&
		(interpreted == intentReadback || interpreted == intentOffProcedure) {
		return m.cancellationReadback(ctx, rec, *crossing, stateVersion, input)
	}
	if held := state.HeldShort; held.cancelled().awaited() != "" &&
		(interpreted == intentReadback || interpreted == intentOffProcedure) {
		return m.departureCancellationReadback(ctx, rec, *held, stateVersion, input)
	}

	// An aircraft Ground lent this position is here to cross, so checking in at
	// the hold line is as good as asking.
	if state.Crossing != nil && state.Crossing.Issued == "" && wantsToCross(interpreted) {
		m.establishContact(rec, state, input)
		return m.cross(ctx, rec, state, input, judged.Slot("runway"))
	}
	if crossing := state.Crossing; crossing != nil && crossing.Issued != "" {
		// Put across and not yet read back. What comes back is checked against
		// the crossing first, because the readback path below only knows
		// takeoff and landing clearances.
		switch {
		case !crossing.ReadBack && (interpreted == intentReadback || interpreted == intentOffProcedure):
			return m.crossingReadback(ctx, rec, state, stateVersion, input)
		case interpreted == intentCrossingRequest:
			// Asked again, usually across the clearance itself, so the crossing
			// already given is repeated.
			rec.Add(eventCrossingRepeated, crossingRepeated{ID: input.TransmissionID()})
			out, err := rec.instruct(input, contract.CategoryClearance, crossing.Words(), crossing.elements())
			return saidWhileHeld(out, crossing.HoldUntil), err
		}
	}

	if state.Continuing != nil && state.Clearance == nil && !input.World.Ownship.OnGround &&
		(interpreted == intentReadback || interpreted == intentOffProcedure) {
		// The pilot is acknowledging the continue. The landing clearance
		// follows when the runway is free, and there is nothing to say until
		// then.
		return rec.Silent("tower_continue_acknowledged")
	}
	if standing := state.Clearance; standing != nil && !standing.ReadBack &&
		(standing.Kind == ClearanceTakeoff || standing.Kind == ClearanceLineUp) &&
		interpreted == intentContact && input.World.Ownship.OnGround &&
		sameRunwayOrNone(standing.Runway, judged.Slot("runway")) {
		// On the ground with a takeoff or line-up clearance not yet read back,
		// a call naming that runway or none is most likely a garbled readback.
		// The readback check decides whether it was one.
		return m.readback(ctx, rec, state, stateVersion, input)
	}
	if standing := state.Clearance; standing != nil && !standing.ReadBack && standing.Kind.Arrival() &&
		(interpreted == intentContact || interpreted == intentInboundReport) &&
		!input.World.Ownship.OnGround && sameRunwayOrNone(standing.Runway, judged.Slot("runway")) {
		// The same for an arrival: a call naming its runway or none while the
		// clearance waits for a readback goes to the readback check, rather
		// than being answered by repeating the clearance.
		return m.readback(ctx, rec, state, stateVersion, input)
	}

	switch interpreted {
	case intentFrequencyChange:
		if state.HandedTo == string(contract.RoleGround) && state.Handoff != "" {
			// Already sent to Ground, and asking for it: the answer is the
			// handoff again.
			return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid), state.handoffElements())
		}
		if input.World.Ownship.OnGround && workedThisArrival(state) {
			// Landed and asking for Ground: the answer is Ground.
			return m.vacated(ctx, rec, state, input, false)
		}
		return m.unplaced(ctx, rec, state, input)

	case intentRadioCheck:
		m.establishContact(rec, state, input)
		return rec.speak(input, contract.CategoryAdvisory, radioCheckWords(callsign))

	case intentContact:
		m.establishContact(rec, state, input)
		if !input.World.Ownship.OnGround {
			// Airborne on this frequency is an arrival, whatever the call
			// opened with. This position's own departure is the exception, and
			// arrival sends it on.
			return m.arrival(ctx, rec, state, input, judged)
		}
		m.noteRunway(ctx, rec, state, input, judged)
		return rec.speak(input, contract.CategoryAdvisory, goAheadWords(callsign))

	case intentDepartureRequest:
		m.establishContact(rec, state, input)
		if out, decided, err := m.readyOnTheRunway(ctx, rec, state, input); decided || err != nil {
			return out, err
		}
		return m.departure(ctx, rec, state, input, judged)

	case intentInboundReport:
		m.establishContact(rec, state, input)
		return m.arrival(ctx, rec, state, input, judged)

	case intentRunwayVacated:
		return m.vacated(ctx, rec, state, input, heard.asksMore())

	case intentGoingAround:
		return m.goingAround(ctx, rec, state, input)

	case intentReadback:
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentOffProcedure, intentUnknown, intentCrossingRequest:
		// Heard clearly, and on no procedural list. "Say again" would tell the
		// pilot the words did not arrive, so they are stood by and answered
		// from what this position holds.
		return m.unplaced(ctx, rec, state, input)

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

func (*Module) establishContact(rec *recorder, state State, input contract.Input) {
	if state.ContactEstablished {
		return
	}
	rec.Add(eventContactEstablished, contactEstablished{Callsign: input.Flight.Callsign})
}

// noteRunway remembers a runway the pilot named on a call that asked for
// nothing, so a later "ready for departure" does not have to name it again.
// It authorizes nothing: it is where the aircraft says it is.
func (m *Module) noteRunway(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) {
	said := judged.Slot("runway")
	if said == "" {
		return
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return
	}
	on, resolved := runwayFor(surface, State{}, said, "")
	if !resolved || samePavement(state.ExpectedRunway, on.spoken) {
		return
	}
	rec.Add(eventExpectedRunway, expectedRunway{Runway: on.spoken})
}

// requestedAgain is the request a "say again" stands for when the last runway
// clearance this position gave never played: the departure, the crossing or
// the arrival it answered.
func requestedAgain(state State, input contract.Input) (judgement, bool) {
	if state.Unheard == nil || !input.Transcript.SayAgain() {
		return judgement{}, false
	}
	unheard := state.Unheard
	slots := contract.Slots{}
	if unheard.Runway != "" {
		slots["runway"] = unheard.Runway
	}
	act := judgement{Intent: intentDepartureRequest, Confidence: 1, Slots: slots}
	if !unheard.Crossing && unheard.Kind.Arrival() {
		act.Intent = intentInboundReport
		switch unheard.Kind {
		case ClearanceOption:
			slots["request"] = "option"
		case ClearanceTouchAndGo:
			slots["request"] = "touch_and_go"
		default:
			slots["request"] = "full_stop"
		}
	}
	return act, true
}
