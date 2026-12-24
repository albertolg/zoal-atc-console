package ground

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// question answers only from an instruction Ground already issued. The model
// selects the requested element; deterministic policy selects the stored fact.
// Exact route, runway, and instruction text never enter the model context.
func (m *Module) question(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	element := slot(judged, "element")
	answered := false
	words := nothingIssuedWords(callsign)

	switch element {
	case "route":
		if state.Taxi != nil {
			answered = true
			if len(state.Taxi.Route) == 0 {
				words = state.Taxi.Words()
			} else {
				words = routeAgainWords(callsign, state.Taxi.Route, state.Taxi.AlongRunways...)
			}
		}
	case "destination":
		if state.Taxi != nil {
			answered = true
			words = destinationAgainWords(callsign, state.Taxi.Destination, state.Taxi.DestinationRunway)
		}
	case "hold_short":
		if held, ok := heldForSpacing(state, input); ok {
			answered, words = true, held
		} else if state.Taxi != nil && state.Taxi.HoldShort != "" {
			answered = true
			words = holdShortWords(callsign, state.Taxi.HoldShort)
		}
	case "crossing":
		// The crossing is not this position's any more, and repeating one it
		// did not give would be inventing authority. What it can say is where
		// the aircraft was sent for it.
		if state.AwayAtTower != "" {
			answered = true
			words = contactTowerWords(callsign, m.offeredTower(ctx, state, input), input.Station.FrequencyHz, m.standard(ctx, input))
		}
	default:
		// With no named part, repeat the most recent movement transaction,
		// which is the taxi unless the aircraft is away being crossed.
		if state.AwayAtTower != "" {
			answered = true
			words = contactTowerWords(callsign, m.offeredTower(ctx, state, input), input.Station.FrequencyHz, m.standard(ctx, input))
		} else if held, ok := heldForSpacing(state, input); ok {
			answered, words = true, held
		} else if state.Taxi != nil {
			answered = true
			words = state.Taxi.Words()
		}
	}

	rec.Add(eventQuestionAsked, questionAsked{Element: element, Answered: answered})
	return rec.speak(input, contract.CategoryAdvisory, words)
}

// acknowledged deliberately says nothing. In particular it does not mark a
// taxi or crossing as read back: "roger" proves neither required element nor
// the aircraft identification FAA readback rules require.
func (*Module) acknowledged(rec *recorder) (contract.Outcome, error) {
	rec.Add(eventAcknowledged, acknowledged{})
	return rec.Silent("ground_pilot_acknowledged")
}

// unable records a refusal without withdrawing, amending, or replacing the
// instruction. Ground needs the pilot's intentions before it can decide what a
// safe alternative is; route generation is not delegated to language.
func (*Module) unable(rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	instructionID := ""
	if state.Taxi != nil {
		instructionID = state.Taxi.ID
	}
	rec.Add(eventUnableReported, unableReported{
		Element: slot(judged, "element"), InstructionID: instructionID,
	})
	return rec.speak(input, contract.CategoryAdvisory,
		unableAcknowledgedWords(input.Flight.Callsign))
}

// heldForSpacing is the instruction standing while Ground has stopped the
// aircraft behind traffic on the taxiway: "hold position, E35L ahead".
//
// It is the answer to "what is the hold-up" ahead of the taxi it interrupted.
// Into Van Nuys FB14 was held behind an E35L and asked for the status; Ground
// answered with the hold short at the end of the taxi, "hold short of runway
// one six left", and then the pilot's readback of it with "negative, hold
// position". Both were Ground's; only one of them was the instruction.
func heldForSpacing(state State, input contract.Input) (contract.Words, bool) {
	if state.SpacingHeld == "" || state.Taxi == nil {
		return nil, false
	}
	words := line("hold_position_traffic_ahead")
	for _, track := range input.World.Tracks {
		if track.ID == state.SpacingHeld {
			if described := strings.TrimSpace(track.AircraftType); described != "" {
				words = line("hold_position_ahead", "traffic", described)
			}
			break
		}
	}
	return address(input.Flight.Callsign, words), true
}
