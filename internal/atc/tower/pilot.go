package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Tower does when somebody talks to it.
//
// The model reads the transmission; everything after that is deterministic.
// Nothing below takes a value from the judgement without resolving it against
// the field diagram or against what Tower itself already said, and nothing
// reaches a radio before the runway it names has actually been taken.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "tower_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_tower_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	// "Say again" for a runway clearance the pilot never heard is a request
	// for the clearance, and it is decided again: the runway taken back when
	// it did not play has to be held before anybody is cleared onto it (FAA JO
	// 7110.65 3-9-6, 3-10-3), and it may be somebody else's by now. Recited
	// from the conversation it cleared an aircraft for takeoff with the runway
	// given away and this position believing nobody was on it (T-2).
	said, asked := m.pressedQuestion(ctx, state, input)
	if _, unheard := requestedAgain(state, input); asked && !unheard {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Tower does with a call it has to understand: read, put on
// record, and answered by what it was.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		// A model that failed, timed out or answered with something Tower
		// cannot parse produces the one safe thing a controller can say. It
		// never produces a guess at what the pilot wanted, and it never puts
		// anybody on a runway.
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
		// Handed on, and what came back is a goodbye, a readback of the new
		// frequency the matcher could not read ("1 2 4.0 2, 8 8 2 1"; "1 to
		// 1.9 good day"), or nothing this position can place. Answering it
		// kept the aircraft here: the CYYZ departure was told "negative" and
		// its whole check-in again, and the CYUL arrival "stand by".
		return rec.Silent("tower_handed_on")
	}
	if heard.Doubted {
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt rather than one this position has
		// no act for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	if interpreted == intentDistress || interpreted == intentUrgency {
		// Before anything about where the aircraft should be: a mayday is
		// answered on whatever frequency it is called, including by a
		// departure this position has already sent on (#1312).
		return m.emergency(ctx, rec, state, input, judged)
	}
	if outcome, taken, err := m.terrainAnswered(ctx, rec, state, stateVersion, input, interpreted); taken || err != nil {
		return outcome, err
	}
	if contract.Role(state.HandedTo).Radar() && !input.World.Ownship.OnGround {
		// A departure this position sent to Departure, still calling here.
		// It has the wrong frequency, and it is told the right one again —
		// never read as an arrival. Out of Ottawa the pilot swapped to the
		// tower's second channel instead of Departure's, called "Ottawa
		// departure, AC21 with you" at a thousand feet, and was cleared to
		// land on the runway they had just left, then sent around.
		if state.Handoff != "" {
			return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid), state.handoffElements())
		}
		channel, _ := m.channelFor(ctx, input, contract.RoleDeparture)
		return rec.instruct(input, contract.CategoryInstruction,
			handOnWords(callsign, positionName(contract.RoleDeparture), channel, input.Station.FrequencyHz, m.standard(ctx, input)),
			contract.ContactElements(string(contract.RoleDeparture), channel, input.Station.FrequencyHz))
	}

	// An aircraft Ground lent this position is here for one thing, and it does
	// not have to ask twice. Checking in is enough, and so is asking; both mean
	// the same thing from an aeroplane at a hold line for a runway this
	// position owns.
	if state.Crossing != nil && state.Crossing.Issued == "" && wantsToCross(interpreted) {
		m.establishContact(rec, state, input)
		return m.cross(ctx, rec, state, input, judged.Slot("runway"))
	}
	if crossing := state.Crossing; crossing != nil && crossing.Issued != "" {
		// Put across and not yet heard saying so. What comes back is checked
		// against the crossing first: "cross runway one five left" is the
		// readback of it, and replaying AC21 at CYYZ answered both of those
		// with "stand by" and then "unable", because the only readback this
		// position knew about was a takeoff or landing clearance.
		switch {
		case !crossing.ReadBack && (interpreted == intentReadback || interpreted == intentOffProcedure):
			return m.crossingReadback(ctx, rec, state, stateVersion, input)
		case interpreted == intentCrossingRequest:
			// Asked again, usually across the clearance itself. The answer
			// is the crossing already given, not a stand-by.
			return rec.instruct(input, contract.CategoryClearance, crossing.Words(), crossing.elements())
		}
	}

	if state.Continuing != nil && state.Clearance == nil && !input.World.Ownship.OnGround &&
		(interpreted == intentReadback || interpreted == intentOffProcedure) {
		// "Runway three three left, continue approach, traffic on runway":
		// the pilot acknowledging the continue. Into Toronto it was judged a
		// remark and stood by, and the reasoning answer held the model while
		// the runway it was waiting for came free (T28). The clearance is
		// coming; there is nothing to say until it does.
		return rec.Silent("tower_continue_acknowledged")
	}
	if standing := state.Clearance; standing != nil && !standing.ReadBack &&
		(standing.Kind == ClearanceTakeoff || standing.Kind == ClearanceLineUp) &&
		interpreted == intentContact && input.World.Ownship.OnGround &&
		sameRunwayOrNone(standing.Runway, judged.Slot("runway")) {
		// The answer to a takeoff clearance, said back badly. Out of
		// Cincinnati "runway two seven, cleared for takeoff" came back as
		// "Air 4T, runway 27, Air Canada 21" — whisper's "cleared for takeoff"
		// — and was answered "Tower, go ahead" as if the pilot had just called
		// (T29). The readback check decides whether it was one.
		return m.readback(ctx, rec, state, stateVersion, input)
	}
	if standing := state.Clearance; standing != nil && !standing.ReadBack && standing.Kind.Arrival() &&
		(interpreted == intentContact || interpreted == intentInboundReport) &&
		!input.World.Ownship.OnGround && sameRunwayOrNone(standing.Runway, judged.Slot("runway")) {
		// A clearance is waiting for its readback, and the pilot has said the
		// runway back with their callsign. Into Miami, "CLNC, runway 09, Air
		// Canada 21" after "runway zero niner, cleared to land" was judged an
		// opening call three times, and each was answered by saying the whole
		// clearance again (T23). It is the readback, and the readback check
		// decides whether it was a good one.
		return m.readback(ctx, rec, state, stateVersion, input)
	}

	switch interpreted {
	case intentFrequencyChange:
		if state.HandedTo == string(contract.RoleGround) && state.Handoff != "" {
			// Already sent to Ground, and asking for it: the answer is the
			// handoff again. Out of Cincinnati "request frequency change to
			// ground", a few seconds after Tower had said "contact Ground one
			// two one point seven", was stood by (T27).
			return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid), state.handoffElements())
		}
		if input.World.Ownship.OnGround && workedThisArrival(state) {
			// Landed and asking for Ground: the answer is Ground (T24). Into
			// Miami "requests frequency change to Miami Ground" was stood by
			// and answered from the answer sheet.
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
			// opened with. "Montreal Tower, AC21, ILS 06L with you" at three
			// thousand feet on the localizer was answered "go ahead", and the
			// pilot had to ask again on short final to be cleared to land.
			// This position's own departure is the exception, and arrival()
			// sends it on instead.
			return m.arrival(ctx, rec, state, input, judged)
		}
		m.noteRunway(ctx, rec, state, input, judged)
		return rec.speak(input, contract.CategoryAdvisory, goAheadWords(callsign))

	case intentDepartureRequest:
		m.establishContact(rec, state, input)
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
		// Heard perfectly, and on no procedural list. "Say again" is false
		// here rather than merely unhelpful — it tells the pilot the words did
		// not arrive — so they are stood by and answered from what this
		// position holds.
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
