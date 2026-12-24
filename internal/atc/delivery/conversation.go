package delivery

import (
	"context"
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transmissions a controller understands perfectly well and cannot act on.
//
// All of them used to become "say again", which is the one answer that is wrong
// for every one of them. "Say again" means the words did not arrive; a pilot who
// hears it repeats themselves, louder and slower, and gets it again. The live
// transcript that started this hardening pass ends with a pilot asking what the
// departure frequency was — a question this controller could have answered off
// its own clearance — and being told to say again.
//
// Three different things, three different answers. A question is answered from
// what was issued. An acknowledgement is answered with silence, because that is
// what a finished exchange sounds like. A request that belongs to somebody else
// is answered by naming them.
//
// None of these invent anything. The question path in particular reads back
// only what this controller already said; if it does not hold an answer, it
// says that rather than producing one.

// question is the pilot asking about the clearance they hold.
func (m *Module) question(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		// Nothing has been issued, so there is nothing to be asked about. This
		// is not a controller failing to understand; it is a pilot asking about
		// something that has not happened.
		rec.Add(eventQuestionAsked, questionAsked{Element: judged.Slot("element"), Answered: false})
		return rec.speak(input, contract.CategoryAdvisory, nothingIssuedWords(callsign))
	}
	clearance := *state.Clearance
	element := judged.Slot("element")
	rec.Add(eventQuestionAsked, questionAsked{Element: element, Answered: true})

	switch element {
	case "departure_frequency":
		if clearance.DepartureFrequencyHz != 0 {
			return rec.speak(input, contract.CategoryAdvisory,
				departureFrequencyWords(callsign, clearance.DepartureFrequencyHz, clearance.Standard))
		}
		// The honest answer, and the one the pilot in the live transcript
		// should have had. This field publishes more than one departure
		// position and nothing in the data says which is theirs, so the
		// clearance carried none and neither does this.
		return rec.speak(input, contract.CategoryAdvisory, noDepartureFrequencyWords(callsign))
	case "altitude":
		if clearance.AltitudeFt == 0 {
			return rec.speak(input, contract.CategoryAdvisory, clearanceAgainWords(callsign, clearance))
		}
		field, issue := m.field(ctx, input)
		flightLevel := issue == "" && field.FlightLevel(float64(clearance.AltitudeFt))
		return rec.speak(input, contract.CategoryAdvisory,
			assignedAltitudeWords(callsign, clearance.AltitudeFt, flightLevel, clearance.Standard))
	case "squawk":
		return rec.speak(input, contract.CategoryAdvisory,
			assignedSquawkWords(callsign, clearance.Squawk))
	case "destination":
		return rec.speak(input, contract.CategoryAdvisory,
			clearedToWords(callsign, clearance))
	default:
		// They asked for it again rather than for a part of it, or it was not
		// clear which part they meant. The whole clearance is the safe answer
		// to both, and it is the same words as the first time.
		return rec.speak(input, contract.CategoryAdvisory, clearanceAgainWords(callsign, clearance))
	}
}

// acknowledged is the pilot saying they heard.
//
// Answered with nothing, which is the whole point. A controller who says
// something back to "roger" has started another exchange; on a shared frequency
// that is a transmission somebody else was waiting to make.
func (*Module) acknowledged(rec *recorder) (contract.Outcome, error) {
	rec.Add(eventAcknowledged, acknowledged{})
	return rec.Silent("delivery_pilot_acknowledged")
}

// elsewhere is a request this position cannot grant.
//
// Understanding it and saying who can is a different thing from not
// understanding it. Nothing here approves any of it: pushback, taxi and the
// runway are not Delivery's to give under any circumstances, and naming Ground
// is not a clearance to do anything.
func (m *Module) elsewhere(ctx context.Context, rec *recorder, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	channel, published := m.positionsFor(ctx, input, contract.RoleGround)
	rec.Add(eventRedirected, redirected{To: string(contract.RoleGround), Published: published})
	if published == 0 {
		// Nobody to send them to. Saying so is better than naming a position
		// this field does not have.
		return rec.speak(input, contract.CategoryAdvisory, onlyDeliveryWords(callsign))
	}
	if channel != 0 && channel == input.Station.FrequencyHz && input.Transcript != nil {
		// Ground is on this channel, and the two are one controller. The call
		// is Ground's to answer, in Ground's words, and nothing is said here.
		body, err := json.Marshal(groundCall{
			Text: input.Transcript.Text, Confidence: input.Transcript.Confidence,
			TurnID: input.Transcript.TurnID, Ordinal: input.Transcript.Ordinal,
		})
		if err != nil {
			return contract.Outcome{}, err
		}
		rec.Coordination = append(rec.Coordination, contract.CoordinationEffect{
			Kind: coordinationCallForGround, From: contract.RoleDelivery, To: contract.RoleGround,
			Payload: body,
		})
		return rec.Silent("delivery_call_given_to_ground")
	}
	// A field working several Ground positions gets the role and no number, for
	// the same reason the handoff does: naming the wrong one of Toronto's three
	// is worse than naming none.
	ground := m.groundCalled(ctx, input)
	return rec.instruct(input, contract.CategoryAdvisory, redirectWords(callsign, ground, channel, input.Station.FrequencyHz, m.standard(ctx, input)),
		append([]contract.Element{contract.Actionless(contract.ElementUnable)}, contract.ContactElements(ground, channel, input.Station.FrequencyHz)...))
}
