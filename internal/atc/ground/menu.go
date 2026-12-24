package ground

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Ground by pressing a button
// (docs/architecture/pilot-menu.md). A press of one Ground still offers is the
// act it names, understood without a model.
const (
	menuPushback   = "pushback"
	menuTaxiOut    = "taxi_departure"
	menuTaxiIn     = "taxi_gate"
	menuHoldShort  = "holding_short"
	menuCrossed    = "crossed_runway"
	menuRadioCheck = "radio_check"
)

// Menu is the calls Ground would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	menu, _ := m.menu(ctx, state, turn.Input)
	if text, owed := owedReadback(state, strings.TrimSpace(turn.Input.Flight.Callsign)); owed &&
		state.Taxi != nil && text == state.Taxi.Text && !state.Taxi.Heard {
		// Not offered until it has played, and a taxi held unspoken has not
		// played at all (contract.Menu.WithoutReadback).
		menu = menu.WithoutReadback()
	}
	return menu.Expecting(m.expected(ctx, state, turn.Input)), nil
}

// expected is the call a pilot makes to Ground with no taxi yet: out from a
// stand, in from anywhere else on the field. Where the aircraft is decides
// it, because that is what decides it for a pilot: one at the gate wants to
// go, one just off a runway wants a gate.
func (m *Module) expected(ctx context.Context, state State, input contract.Input) string {
	if state.Taxi != nil && state.Taxi.Unspoken {
		// Across a runway and given back, with the rest of the taxi held
		// until the pilot calls: the check-in is the call (#1092).
		return menuCrossed
	}
	if state.Taxi != nil || !input.World.Ownship.OnGround {
		return ""
	}
	if state.Parked {
		// In at its stand: the pilot calls when they want to go.
		return ""
	}
	if state.heldForTraffic() {
		// Held for traffic, the request is still open and the taxi follows
		// unasked (resumeHeldTaxi): there is nothing for the pilot to say.
		return ""
	}
	field, issue := m.field(ctx, input)
	if field == nil || issue != "" {
		return ""
	}
	if push := state.Pushback; push != nil {
		// Held, Ground approves it unasked; approved, the pilot asks for the
		// taxi once they have been pushed and stopped.
		if !push.Approved || pushing(field, *push, input.World.Ownship) {
			return ""
		}
		return menuTaxiOut
	}
	if _, needed := m.pushOff(ctx, field, input); needed {
		return menuPushback
	}
	if node, meters, found := field.nearest(input.World.Ownship); found && meters <= locatedMeters &&
		node.Kind == contract.SurfaceParking {
		return menuTaxiOut
	}
	if !state.Emergency && m.departingHere(ctx, input) {
		// Away from a stand and still going somewhere else: a departure
		// handed back across the field, not an arrival. Out of Toronto
		// WJA647, filed to Calgary, crossed 23 on its way to 15L, was given
		// to a Ground that had no taxi for it, and this offered it the gate
		// first. It asked for Gate A3, nose to nose with the departures
		// queued behind it, and neither could move.
		return menuTaxiOut
	}
	return menuTaxiIn
}

// departingHere is a flight whose filed plan leaves this field for another.
// Without a plan it is no evidence, and where the aircraft is decides.
func (m *Module) departingHere(ctx context.Context, input contract.Input) bool {
	if m.plans == nil || input.Flight.ID == "" {
		return false
	}
	plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID)
	if err != nil || !found {
		return false
	}
	here := strings.TrimSpace(input.Station.Facility)
	origin, destination := strings.TrimSpace(plan.Origin), strings.TrimSpace(plan.Destination)
	return here != "" && strings.EqualFold(origin, here) &&
		destination != "" && !strings.EqualFold(destination, here)
}

// menu is the calls offered, and the act and slots each one stands for.
func (m *Module) menu(ctx context.Context, state State, input contract.Input) (contract.Menu, map[string]judgement) {
	acts := map[string]judgement{}
	var menu contract.Menu
	offer := contract.Offering(&menu, acts)
	callsign := strings.TrimSpace(input.Flight.Callsign)
	station := contract.PilotStationName(ctx, input.Station, m.airports, "Ground")

	if phrase, owed := owedPhrase(state, callsign); owed {
		item := readback.Item(readback.Instruction{Text: phrase.Text, Spoken: heardIn(input, phrase.Words())}, callsign)
		contract.Offer(&menu, acts, item, intentReadback, nil)
	}
	taxi := state.Taxi
	if taxi != nil && taxi.Unspoken {
		// Tower gave the aircraft back while the pilot was on its frequency,
		// so the continuation is held for their first call here. Nothing else
		// on this menu applies until it is said: the readback is of words not
		// yet played, and the next hold line has not been given (#1092).
		label, sentence := "Check in", station+", "+callsign
		if taxi.Crossed != "" {
			label = "Crossed runway " + taxi.Crossed
			sentence += ", crossed runway " + taxi.Crossed
		}
		menu.Items = append([]contract.MenuItem{{Key: menuCrossed, Label: label, Sentence: sentence}}, menu.Items...)
		acts[menuCrossed] = judgement{Intent: intentContact, Confidence: 1, Slots: contract.Slots{}}
	}
	if taxi != nil && !taxi.Unspoken && !taxi.Inbound && !state.HandedToTower && state.OfferedToTower == "" {
		// Not once the report has been made: the aircraft is Tower's, or
		// about to be.
		// At the end of the route, or at the runway it crosses: the report
		// that has Ground give the aircraft on, or clear it across.
		runway := taxi.HoldShort
		if runway == "" && taxi.DestinationRunway {
			runway = taxi.Destination
		}
		if runway != "" {
			offer(menuHoldShort, "Holding short "+runway,
				station+", "+callsign+", holding short runway "+runway,
				intentHoldShortReport, contract.Slots{"runway": runway})
		}
	}
	if taxi == nil && state.Pushback == nil {
		if field, issue := m.field(ctx, input); field != nil && issue == "" {
			if _, needed := m.pushOff(ctx, field, input); needed {
				offer(menuPushback, "Request pushback", station+", "+callsign+", request pushback", intentPushback, nil)
			}
		}
	}
	if taxi == nil {
		// Off a runway rather than at a stand, the gate is the call a pilot
		// makes, so it is the first one offered: likeliest first.
		inbound := m.expected(ctx, state, input) == menuTaxiIn
		toGate := func() {
			offer(menuTaxiIn, "Taxi to the gate",
				station+", "+callsign+", request taxi to the gate", intentTaxiRequest,
				contract.Slots{"destination": "gate"})
		}
		if inbound {
			toGate()
		}
		out := station + ", " + callsign + ", request taxi"
		inUse := m.inUse(ctx, input)
		var options []choiceOption
		for _, end := range m.runwayEnds(ctx, input) {
			if strings.EqualFold(end, inUse) {
				continue
			}
			options = append(options, choiceOption{
				Key: "taxi_runway:" + end, Label: "Runway " + end,
				Sentence: out + " to runway " + end,
				Act:      intentTaxiRequest, Slots: contract.Slots{"destination": "runway " + end},
			})
		}
		const requestTaxi = "Request taxi"
		key, label := "taxi_runway", "Other runway"
		switch {
		case inUse != "":
			offer(menuTaxiOut, requestTaxi, out+", runway "+inUse, intentTaxiRequest,
				contract.Slots{"destination": "runway " + inUse})
		case len(options) == 0:
			offer(menuTaxiOut, requestTaxi, out, intentTaxiRequest, nil)
		default:
			// The controller cannot supply a runway. Let the pilot choose
			// before calling so the request carries a destination.
			key, label = menuTaxiOut, requestTaxi
		}
		if item, ok := contract.Choose(key, label, options, acts); ok {
			menu.Items = append(menu.Items, item)
		}
		if !inbound {
			toGate()
		}
	}
	// Questions go where every unplaced call goes, and are answered there
	// from the sheet without a model.
	for _, item := range m.questionItems(ctx, state, input, station, callsign) {
		offer(item.Key, item.Label, item.Sentence, intentOffProcedure, nil)
	}
	offer(menuRadioCheck, "Radio check", station+", "+callsign+", radio check", intentRadioCheck, nil)
	// The channel Ground has told the pilot to contact: Tower's, whether the
	// aircraft was given to it to depart or lent to it to cross. A crossing
	// is "contact Tower" as much as a departure is, and a cockpit flying by
	// button that was not offered the channel had no way to reach the one
	// position that could cross it.
	if state.HandedToTower || state.AwayAtTower != "" {
		menu.NextFrequencyHz = m.offeredTower(ctx, state, input)
	}
	return menu, acts
}

// owedReadback is the instruction the pilot owes back, worded exactly as each
// of Ground's readback checks words it.
func owedReadback(state State, callsign string) (string, bool) {
	phrase, owed := owedPhrase(state, callsign)
	return phrase.Text, owed
}

// owedPhrase is the instruction owed back, in every language it was said in.
func owedPhrase(state State, callsign string) (contract.Phrase, bool) {
	switch {
	// A hold read back is owed no more, and nothing else is while it stands:
	// what is outstanding is the hold, not the taxi read back before it.
	case state.SpacingHeld != "":
		return contract.PhraseOf(address(callsign, line("hold_position"))), !state.HoldReadBack
	case state.Taxi == nil && state.heldForTraffic():
		return contract.PhraseOf(holdForTrafficWords(callsign, state.HeldForTraffic)), !state.HoldReadBack
	case state.Taxi != nil && !state.Taxi.ReadBack && strings.TrimSpace(state.Taxi.Text) != "":
		return state.Taxi.Phrase, true
	default:
		return contract.Phrase{}, false
	}
}

// choiceOption is one value a choice offers, and the call it makes.
type choiceOption = contract.Choice[intent]

// runwayEnds is every runway end the field publishes.
func (m *Module) runwayEnds(ctx context.Context, input contract.Input) []string {
	if m.surfaces == nil || input.Station.Facility == "" {
		return nil
	}
	surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility)
	if err != nil || !found {
		return nil
	}
	var ends []string
	for _, runway := range surface.Runways {
		for _, end := range runway.Ends {
			if ident := strings.TrimSpace(end.Ident); ident != "" {
				ends = append(ends, ident)
			}
		}
	}
	return ends
}

// pressed is the act a pressed item stands for, when Ground still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (hearing, bool) {
	if input.Transcript == nil || input.Transcript.Selection == nil {
		return hearing{}, false
	}
	_, acts := m.menu(ctx, state, input)
	act, ok := acts[input.Transcript.Selection.Key]
	if !ok {
		return hearing{}, false
	}
	return hearing{Act: act}, true
}
