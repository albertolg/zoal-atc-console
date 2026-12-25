package delivery

import (
	"context"
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Transmissions a controller understands and cannot act on.
//
// "Say again" would be wrong for these, because the words did arrive. A
// question is answered from what was already issued, an acknowledgement is
// answered with silence, and a request that belongs to another position is
// answered by naming it.

// question is the pilot asking about the clearance they hold.
func (m *Module) question(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		// Nothing has been issued, so there is nothing to ask about.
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
		// The clearance carried no departure frequency, so none is given here.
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
		// They asked for all of it, or it is not clear which part they meant. The
		// whole clearance answers both.
		return rec.speak(input, contract.CategoryAdvisory, clearanceAgainWords(callsign, clearance))
	}
}

// acknowledged is the pilot saying they heard. It gets no reply, which would
// only occupy the frequency and start another exchange.
func (*Module) acknowledged(rec *recorder) (contract.Outcome, error) {
	rec.Add(eventAcknowledged, acknowledged{})
	return rec.Silent("delivery_pilot_acknowledged")
}

// elsewhere is a request this position cannot grant, such as pushback or taxi.
// The pilot is told who can, which approves nothing.
func (m *Module) elsewhere(ctx context.Context, rec *recorder, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	channel, published := m.positionsFor(ctx, input, contract.RoleGround)
	rec.Add(eventRedirected, redirected{To: string(contract.RoleGround), Published: published})
	if published == 0 {
		// The field publishes no Ground position to send them to.
		return rec.speak(input, contract.CategoryAdvisory, onlyDeliveryWords(callsign))
	}
	if channel != 0 && channel == input.Station.FrequencyHz && input.Transcript != nil {
		// Ground works this same frequency, so the call is passed to it and
		// nothing is said here.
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
	// Where no channel is known, the redirect names the position alone.
	ground := m.groundCalled(ctx, input)
	return rec.instruct(input, contract.CategoryAdvisory, redirectWords(callsign, ground, channel, input.Station.FrequencyHz, m.standard(ctx, input)),
		append([]contract.Element{contract.Actionless(contract.ElementUnable)}, contract.ContactElements(ground, channel, input.Station.FrequencyHz)...))
}
