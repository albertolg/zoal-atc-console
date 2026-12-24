package ground

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Ground does when somebody talks to it.
//
// The model reads the transmission; everything after that is deterministic.
// Nothing below takes a value from the judgement without resolving it against
// the airport diagram or against what Ground itself already said.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
	if (state.HandedToTower || state.AwayAtTower != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "ground_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_ground_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	// "Say again" for a taxi the pilot never heard is a request for it, and
	// it is decided again: the pavement given back when it did not play has
	// to be taken before anybody is sent along it, and the hold short in it is
	// one this position must be watching. Recited from the conversation, the
	// pilot taxied with no instruction in force and nobody watching the
	// runway they were told to hold short of (G-3).
	said, asked := m.pressedQuestion(ctx, state, input)
	if _, unheard := taxiAgain(state, input); asked && !unheard {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Ground does with a call it has to understand: read, put on
// record, and answered by what it was.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		// A model that failed, timed out or answered with something Ground
		// cannot parse produces the one safe thing a controller can say. It
		// never produces a guess at what the pilot wanted.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	if slot(judged, "runway", "hold_short") != "" {
		if field, _ := m.field(ctx, input); field != nil {
			for _, name := range []string{"runway", "hold_short"} {
				if said := slot(judged, name); said != "" {
					judged.Slots[name] = field.surface.CurrentRunway(said)
				}
			}
		}
	}
	callsign := input.Flight.Callsign
	if heard.Doubted {
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt rather than one this position has no
		// act for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	if needsGoodCapture(interpreted) && !heardWellEnough(input) {
		return rec.speak(input, contract.CategorySayAgain, notReadableWords(callsign))
	}
	if needsSettledIdentity(interpreted) {
		if settled, claimed := spokenIdentityMatches(m.telephony, input, judged); !settled {
			rec.Add(eventIdentityUnsettled, identityUnsettled{
				Claimed: claimed, Known: input.Flight.Callsign, Intent: string(interpreted),
			})
			return rec.speak(input, contract.CategorySayAgain,
				verifyCallsignWords(callsign, claimed))
		}
	}

	if taxi := state.Taxi; taxi != nil && taxi.Unspoken && owedTheTaxi(interpreted) {
		// Tower gave the aircraft back across a runway while the pilot was
		// still on its frequency, so the rest of the taxi was decided and never
		// said. At CYYZ the pilot then called "crossed runway 15L on Romeo" and
		// "with you", and was stood by and told "go ahead" by a position that
		// was holding their instruction. It is the answer to either.
		words := taxi.Words()
		rec.Add(eventTaxiResumed, taxiResumed{
			NextHoldShort: taxi.HoldShort, TransmissionID: input.TransmissionID(), Phrase: taxi.Phrase,
			IssuedAtTurn: input.Flight.TurnsCaptured,
		})
		return rec.instruct(input, contract.CategoryInstruction, words, taxi.taxiElements(taxi.HoldShort),
			readbackTimer(input.TransmissionID(), input.Since(), words))
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		return m.emergency(rec, state, input, judged)

	case intentRadioCheck:
		m.establishContact(rec, state, input)
		return rec.speak(input, contract.CategoryAdvisory,
			radioCheckWords(callsign, readability(input)))

	case intentContact:
		m.establishContact(rec, state, input)
		m.rememberReportedPosition(rec, state, input, judged)
		return rec.speak(input, contract.CategoryAdvisory, goAheadWords(callsign))

	case intentTaxiRequest:
		m.establishContact(rec, state, input)
		return m.taxi(ctx, rec, state, input, judged)

	case intentPushback:
		m.establishContact(rec, state, input)
		return m.pushback(ctx, rec, state, input)

	case intentTaxiDetail:
		m.establishContact(rec, state, input)
		return m.taxiDetail(ctx, rec, state, input, judged)

	case intentClearanceRequest:
		m.establishContact(rec, state, input)
		return m.clearanceElsewhere(ctx, rec, state, input)

	case intentCrossingRequest:
		m.establishContact(rec, state, input)
		return m.crossingRequest(ctx, rec, state, input, judged)

	case intentProgressive:
		return m.progressiveRequest(ctx, rec, state, input)

	case intentOffRoute:
		m.establishContact(rec, state, input)
		return m.reportedOffRoute(ctx, rec, state, input, judged)

	case intentReadback:
		return m.readback(ctx, rec, state, stateVersion, input, judged)

	case intentHoldShortReport:
		return m.holdShortReport(ctx, rec, state, input, judged)

	case intentUnable:
		return m.unable(rec, state, input, judged)

	case intentQuestion:
		return m.question(ctx, rec, state, input, judged)

	case intentAcknowledgement:
		return m.acknowledged(rec)

	case intentOffProcedure, intentUnknown:
		// Heard perfectly, and on no procedural list. "Say again" is false
		// here rather than merely unhelpful — it tells the pilot the words did
		// not arrive — so they are stood by and answered from what this
		// position holds. Audio the transcriber could barely read does not
		// reach this: that is a transmission that genuinely did not arrive.
		if !heardWellEnough(input) {
			return rec.speak(input, contract.CategorySayAgain, notReadableWords(callsign))
		}
		m.establishContact(rec, state, input)
		if anyGate(state, input) {
			// Ground asked which gate, and the answer is that there is
			// none. Into Chicago "Please assign your gate" was read as a
			// remark, stood by, and answered "Ground has no information on
			// that" — on the one turn Ground gives a gate for (G62).
			judged.Slots = map[string]string{"destination": "gate"}
			return m.taxiDetail(ctx, rec, state, input, judged)
		}
		return m.unplaced(ctx, rec, state, input)

	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and puts on record what was made of it, a judgement
// that failed included.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	if judgeErr == nil {
		heard.pastTheReadback(state, input)
	}
	// A newer transmission that has reached this position is the thing to
	// answer now, and the older question is retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	turn := heard.Observed(intentUnknown, judgeErr)
	observation := pilotTurnObserved{
		Intent: turn.Intent, JudgementIssue: turn.JudgementIssue, Also: turn.Also,
		Deferred: heard.deferred(),
	}
	if strings.TrimSpace(input.Flight.Callsign) == "" && judgeErr == nil {
		observation.Callsign = strings.TrimSpace(slot(heard.primary(), "callsign"))
	}
	rec.Add(eventPilotTurnObserved, observation)
	return heard, judgeErr
}

// clearanceElsewhere sends a pilot asking Ground for a clearance to the
// position that issues it, by name and channel: "contact Clearance Delivery
// one two one point three". Ground does not issue clearances. A field that
// publishes no Delivery position has nowhere to send them, and the request is
// worked like anything else this position has no act for.
//
// Except to an aircraft Ground is already taxiing to its departure runway. It
// has whatever clearance it is going to get from Delivery, and the one it is
// asking for is the runway, which is Tower's at the end of the taxi. Into Van
// Nuys FB14, held behind traffic on its way to 16R, asked for "clearance for
// takeoff" and was told to contact Clearance Delivery. It is told the
// instruction it is working to instead, and Ground hands it to Tower at the
// runway as it does every departure.
func (m *Module) clearanceElsewhere(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if taxi := state.Taxi; taxi != nil && taxi.DestinationRunway && state.AwayAtTower == "" {
		words, held := heldForSpacing(state, input)
		if !held {
			words = taxi.Words()
		}
		rec.Add(eventQuestionAsked, questionAsked{Element: "runway", Answered: true})
		return rec.speak(input, contract.CategoryAdvisory, words)
	}
	if !m.publishes(ctx, input, contract.RoleDelivery) {
		return m.unplaced(ctx, rec, state, input)
	}
	rec.Add(eventClearanceReferred, clearanceReferred{})
	channel := m.channelFor(ctx, input, contract.RoleDelivery)
	if channel != 0 && channel == input.Station.FrequencyHz {
		// Clearance delivery is worked on this channel, because the field
		// publishes no Delivery of its own (FAA JO 7210.3 combined
		// positions). The pilot stays here and the next call is Delivery's.
		rec.coordinate(coordinationHandoff, contract.RoleDelivery, crossingCoordination{
			Callsign: input.Flight.Callsign, Purpose: "clearance",
		})
	}
	return rec.instruct(input, contract.CategoryInstruction,
		contactDeliveryWords(input.Flight.Callsign, channel, input.Station.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements("delivery", channel, input.Station.FrequencyHz))
}

// publishes is whether the field this position works publishes a position
// for the role.
func (m *Module) publishes(ctx context.Context, input contract.Input, role contract.Role) bool {
	if m.stations == nil || input.Station.Facility == "" {
		return false
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return false
	}
	for _, station := range stations {
		if station.Role == role {
			return true
		}
	}
	return false
}

func (*Module) establishContact(rec *recorder, state State, input contract.Input) {
	if state.ContactEstablished {
		return
	}
	rec.Add(eventContactEstablished, contactEstablished{Callsign: input.Flight.Callsign})
}

// rememberReportedPosition retains a position from the opening call without
// turning that call into a taxi request. It can help a later explicit request,
// but a bare fragment is accepted only after Ground has actually asked for it.
func (*Module) rememberReportedPosition(rec *recorder, state State, input contract.Input, judged judgement) {
	origin := slot(judged, "origin")
	if origin == "" {
		return
	}
	conversation := TaxiConversation{Origin: origin, UpdatedAt: input.Since()}
	if pending := state.openTaxiConversation(input.Since()); pending != nil {
		conversation = *pending
		conversation.Origin = origin
		conversation.UpdatedAt = input.Since()
	}
	rec.Add(eventTaxiRequestNoted, taxiRequestNoted{Conversation: conversation})
}

// owedTheTaxi is a call that an instruction this position holds and has not
// said answers: checking in, or saying where they are.
//
// A readback is one too. Nothing can be read back that was never said: into
// Toronto, "Toronto Ground, Air Canada 21, with you, taxi on runway echo" came
// back from the model as a readback, was checked against the continuation the
// pilot had never heard, and was told "negative" (G60). It is a check-in.
func owedTheTaxi(said intent) bool {
	switch said {
	case intentContact, intentOffProcedure, intentUnknown, intentHoldShortReport, intentReadback:
		return true
	default:
		return false
	}
}

// taxiAgain is the request a "say again" stands for when the last taxi
// instruction never played: the same destination asked for again.
func taxiAgain(state State, input contract.Input) (judgement, bool) {
	if state.Unheard == nil || state.Taxi != nil || !input.Transcript.SayAgain() {
		return judgement{}, false
	}
	destination := state.Unheard.Destination
	if state.Unheard.DestinationRunway {
		destination = "runway " + destination
	}
	return judgement{Intent: intentTaxiRequest, Confidence: 1, Slots: contract.Slots{"destination": destination}}, true
}
