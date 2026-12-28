package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Tower by pressing a button
// (docs/architecture/pilot-menu.md). A press of one Tower still offers is the
// act it names, understood without a model.
const (
	menuReady      = "ready_departure"
	menuCross      = "request_crossing"
	menuInbound    = "inbound_landing"
	menuVacated    = "runway_vacated"
	menuGoingRound = "going_around"
	menuRadioCheck = "radio_check"
)

// Menu is the calls Tower would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	menu, _ := m.menu(ctx, state, turn.Input)
	if text, owed := owedReadback(state, strings.TrimSpace(turn.Input.Flight.Callsign)); owed &&
		!owedHeard(state, text) {
		menu = menu.WithoutReadback()
	}
	return menu.Expecting(m.expected(ctx, state, turn.Input, menu)), nil
}

// expected is the one call Tower's state offers on the ground or in the air:
// the crossing, ready for departure, or inbound for landing. It is clear of the
// runway once the aircraft is vacatedMeters from it. The AI pilots press the
// expected call, so one that has already been made must not be expected again.
func (m *Module) expected(ctx context.Context, state State, input contract.Input, menu contract.Menu) string {
	for _, key := range []string{menuGoingRound, menuCross, menuReady, menuInbound} {
		if key == menuGoingRound && !(state.GoAroundIssued && !state.GoAroundAcknowledged) {
			// Expected only as the answer to this position's own go-around. It
			// is offered to every arrival cleared to land, for a pilot who
			// decides to, but a normal flight does not say it.
			continue
		}
		if key == menuInbound && state.Continuing != nil {
			// Told to continue, the arrival has made its call and is owed the
			// clearance. The button stays for a pilot who wants to call again.
			continue
		}
		if key == menuCross && state.Crossing != nil && state.Crossing.Cancelled != nil {
			// Its crossing was cancelled, and is given again without a call. The
			// button stays for a pilot who wants to go now.
			continue
		}
		if key == menuReady && state.HeldShort != nil && !state.HeldShort.callsWhenReady() {
			// Held short, the departure has made its call and is owed the
			// takeoff, which Tower issues as the runway clears. The button
			// stays for a pilot who wants to call again. One that lost its
			// clearance by not going is told to call.
			continue
		}
		if menu.Lists(key) {
			return key
		}
	}
	if !menu.Lists(menuVacated) {
		return ""
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return ""
	}
	runway, found := surface.FindRunway(saidRunway(state))
	if !found {
		return ""
	}
	if meters, measurable := metersFromRunway(runway, input.World.Ownship); measurable && meters >= vacatedMeters {
		return menuVacated
	}
	return ""
}

func (m *Module) menu(ctx context.Context, state State, input contract.Input) (contract.Menu, map[string]judgement) {
	acts := map[string]judgement{}
	var menu contract.Menu
	offer := contract.Offering(&menu, acts)
	callsign := strings.TrimSpace(input.Flight.Callsign)
	station := contract.PilotStationName(ctx, input.Station, m.airports, "Tower")
	onGround := input.World.Ownship.OnGround

	if phrase, owed := owedPhrase(state, callsign); owed {
		item := readback.Item(readback.Instruction{Text: phrase.Text, Spoken: heardIn(input, phrase.Words())}, callsign)
		contract.Offer(&menu, acts, item, intentReadback, nil)
	}

	runway := state.ExpectedRunway
	if runway == "" {
		runway = m.inUse(ctx, input)
	}
	callsWhenReady := state.HeldShort.callsWhenReady()
	if callsWhenReady {
		runway = state.HeldShort.Runway
	}
	clearance := state.Clearance
	crossing := state.Crossing
	switch {
	case onGround && crossing != nil && crossing.Issued == "" && !crossing.Started && crossing.Runway != "":
		// Lent by Ground to get across, and not across yet: the call is the
		// crossing, not the departure.
		offer(menuCross, "Cross "+crossing.Runway,
			station+", "+callsign+", holding short runway "+crossing.Runway+", request crossing",
			intentCrossingRequest, contract.Slots{"runway": crossing.Runway})
	case onGround && crossing != nil && crossing.HoldShort == "":
		// Put across and going back to Ground on the other side: there is
		// nothing to ask Tower for until then.
	case onGround && workedThisArrival(state) && state.HeldShort.cancelled() == nil &&
		(clearance == nil || clearance.Kind.Arrival()):
		// Landed on this position's runway: the report that gives it back. A
		// takeoff clearance holds the runway too, also for a while after it is
		// cancelled, and a departure has nothing to be clear of.
		vacated := station + ", " + callsign + ", clear of the runway"
		offer(menuVacated, "Clear of runway", vacated, intentRunwayVacated, nil)
	case onGround && clearance == nil && state.HandedTo == "":
		ready := station + ", " + callsign + ", ready for departure"
		slots := contract.Slots{}
		if runway != "" {
			ready += ", runway " + runway
			slots["runway"] = runway
		}
		offer(menuReady, "Ready for departure", ready, intentDepartureRequest, slots)
	case !onGround && clearance != nil && clearance.Kind.Arrival():
		offer(menuGoingRound, "Going around", station+", "+callsign+", going around", intentGoingAround, nil)
	case !onGround && state.GoAroundIssued && !state.GoAroundAcknowledged && state.HandedTo == "":
		// Sent around by this position: "going around" is the answer owed, and
		// the missed approach follows it.
		offer(menuGoingRound, "Going around", station+", "+callsign+", going around", intentGoingAround, nil)
	case !onGround && clearance == nil && state.HandedTo == "":
		inbound := station + ", " + callsign + ", inbound for landing"
		ends := []string{runway}
		if runway == "" {
			// Nothing says which runway is in use, so there is one button for
			// each end. A call answered "say runway" could not be answered by a
			// pilot calling by button.
			ends = runwayEnds(m.field(ctx, input))
		}
		switch {
		case len(ends) == 1 && ends[0] == "":
			offer(menuInbound, "Inbound for landing", inbound, intentInboundReport,
				contract.Slots{"request": "full_stop"})
		case len(ends) == 1:
			offer(menuInbound, "Landing "+ends[0], inbound+", runway "+ends[0], intentInboundReport,
				contract.Slots{"request": "full_stop", "runway": ends[0]})
		default:
			var options []choiceOption
			for _, end := range ends {
				options = append(options, choiceOption{
					Key: menuInbound + ":" + end, Label: "Runway " + end,
					Sentence: inbound + ", runway " + end, Act: intentInboundReport,
					Slots: contract.Slots{"request": "full_stop", "runway": end},
				})
			}
			if item, ok := contract.Choose(menuInbound, "Inbound for landing", options, acts); ok {
				menu.Items = append(menu.Items, item)
			}
		}
	}
	// Questions go where every unplaced call goes, and are answered there
	// from the sheet without a model.
	for _, item := range m.questionItems(ctx, state, input, station, callsign) {
		offer(item.Key, item.Label, item.Sentence, intentOffProcedure, nil)
	}
	offer(menuRadioCheck, "Radio check", station+", "+callsign+", radio check", intentRadioCheck, nil)
	menu.NextFrequencyHz = state.HandedToHz
	return menu, acts
}

// runwayEnds is every runway end the field publishes, or one blank entry where
// it publishes no diagram, so the call is still offered without a runway.
func runwayEnds(surface contract.Surface, _ string) []string {
	var ends []string
	for _, runway := range surface.Runways {
		for _, end := range runway.Ends {
			if ident := strings.TrimSpace(end.Ident); ident != "" {
				ends = append(ends, ident)
			}
		}
	}
	if len(ends) == 0 {
		return []string{""}
	}
	return ends
}

// owedHeard reports whether the instruction owed back has played in the
// cockpit (contract.Menu.WithoutReadback). A hold short said again is
// answered on the spot: whether it has played is not tracked, only whether it
// was read back (HeldShort.ReadBack).
func owedHeard(state State, text string) bool {
	switch {
	case state.Crossing != nil && state.Crossing.Text == text:
		return state.Crossing.Heard
	case state.Crossing != nil && state.Crossing.Cancelled != nil && state.Crossing.Cancelled.Text == text:
		return state.Crossing.Cancelled.Heard
	case state.HeldShort.cancelled() != nil && state.HeldShort.Cancelled.Text == text:
		return state.HeldShort.Cancelled.Heard
	case state.Clearance != nil && state.Clearance.Text == text:
		return state.Clearance.Heard
	default:
		return true
	}
}

// owedReadback is the instruction the pilot owes back, worded exactly as each
// of Tower's readback checks words it, in the order the pilot's turn is
// dispatched to them.
func owedReadback(state State, callsign string) (string, bool) {
	phrase, owed := owedPhrase(state, callsign)
	return phrase.Text, owed
}

// owedPhrase is the instruction owed back, in every language it was said in.
func owedPhrase(state State, callsign string) (contract.Phrase, bool) {
	switch {
	case state.Crossing != nil && state.Crossing.Issued != "" && !state.Crossing.ReadBack &&
		strings.TrimSpace(state.Crossing.Text) != "":
		return state.Crossing.Phrase, true
	case state.Crossing != nil && state.Crossing.Cancelled.awaited() != "":
		return state.Crossing.Cancelled.Phrase, true
	case state.Clearance != nil && !state.Clearance.ReadBack && strings.TrimSpace(state.Clearance.Text) != "":
		return state.Clearance.Phrase, true
	case state.besideOwed():
		return state.Beside.Phrase, true
	case state.Clearance == nil && state.HeldShort.cancelled().awaited() != "":
		return state.HeldShort.Cancelled.Phrase, true
	case state.Clearance == nil && state.HeldShort != nil && !state.HeldShort.ReadBack:
		return contract.PhraseOf(holdShortWords(callsign, state.HeldShort.Runway, nil)), true
	default:
		return contract.Phrase{}, false
	}
}

// choiceOption is one value a choice offers, and the call it makes.
type choiceOption = contract.Choice[intent]

// pressed is the act a pressed item stands for, when Tower still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (judgement, bool) {
	if input.Transcript == nil || input.Transcript.Selection == nil {
		return judgement{}, false
	}
	_, acts := m.menu(ctx, state, input)
	act, ok := acts[input.Transcript.Selection.Key]
	return act, ok
}
