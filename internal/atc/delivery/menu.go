package delivery

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Delivery by pressing a button
// (docs/architecture/pilot-menu.md). Each key is Delivery's own and stands for
// an act its judge would otherwise have had to hear: a press of one it still
// offers is that act, understood, and no model is asked.
const (
	menuClearance  = "clearance_ifr"
	menuVFR        = "vfr_departure"
	menuRadioCheck = "radio_check"
	menuSID        = "sid:"
)

// departureChoice is the departure procedures off the runway in use, and none,
// for the pilot to pick (FAA JO 7110.65 4-3-2 c makes both theirs to ask).
func (m *Module) departureChoice(ctx context.Context, input contract.Input, station, callsign string) (contract.MenuItem, bool) {
	if m.configuration == nil || input.Station.Facility == "" {
		return contract.MenuItem{}, false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.MenuItem{}, false
	}
	inUse, known, err := m.configuration.InUse(ctx, input.Station.Facility, contract.FiledQuery(ctx, m.plans, input.Flight.ID, input.Station.Facility, contract.DepartureQuery(input)))
	if err != nil || !known {
		return contract.MenuItem{}, false
	}
	item := contract.MenuItem{Key: "departure", Label: "Departure"}
	for _, procedure := range field.Departures(inUse.Runway) {
		if len(item.Options) >= contract.MaxOptions-1 {
			break
		}
		ident := strings.TrimSpace(procedure.Ident)
		if ident == "" {
			continue
		}
		item.Options = append(item.Options, contract.MenuItem{
			Key: menuSID + ident, Label: ident,
			Sentence: station + ", " + callsign + ", request the " + ident + " departure",
		})
	}
	if len(item.Options) == 0 {
		return contract.MenuItem{}, false
	}
	item.Options = append(item.Options, contract.MenuItem{
		Key: menuSID + "NONE", Label: "No SID",
		Sentence: station + ", " + callsign + ", request no SID",
	})
	return item, true
}

// Menu is the calls Delivery would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	menu := m.menu(ctx, state, turn.Input)
	if clearance := state.Clearance; clearance != nil && !clearance.Heard {
		// Not offered until it has played (contract.Menu.WithoutReadback).
		menu = menu.WithoutReadback()
	}
	if state.Clearance == nil && m.departingHere(ctx, turn.Input) {
		// A departure at a field with Delivery calls it first.
		menu = menu.Expecting(menuClearance)
	}
	return menu, nil
}

// departingHere is whether the aircraft could be departing this field, as
// the clearance's own gate reads it (placed): an aircraft this console sees
// airborne or on the ground at another airport is offered no departure from
// here. At LaGuardia, JZA536, on the channel Billy Bishop's Ground and
// Delivery share with LaGuardia Ground, was offered Billy Bishop's IFR
// clearance as the call expected, and asked for it (#1295).
func (m *Module) departingHere(ctx context.Context, input contract.Input) bool {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return true
	}
	where, _ := placed(field, input)
	return where.clears()
}

func (m *Module) menu(ctx context.Context, state State, input contract.Input) contract.Menu {
	callsign := strings.TrimSpace(input.Flight.Callsign)
	station := contract.PilotStationName(ctx, input.Station, m.airports, "Clearance")
	var menu contract.Menu
	if state.HandedToGround {
		menu.NextFrequencyHz = state.GroundHz
	}
	if clearance := state.Clearance; clearance != nil && !clearance.ReadBack && !state.HandedToGround {
		// The clearance is outstanding, so saying it back is what this
		// position is waiting for.
		instruction := m.owedReadback(ctx, &recorder{}, state, input)
		item := readback.Item(instruction, callsign)
		// A clearance taken by datalink is acknowledged by datalink: the
		// WILCO is its readback.
		item.Datalink = m.datalinkClearance(ctx, input)
		menu.Items = append(menu.Items, item)
	}
	here := state.Clearance != nil || m.departingHere(ctx, input)
	if here && !state.HandedToGround && (state.Clearance == nil || state.Clearance.Rules == RulesIFR) {
		if item, ok := m.departureChoice(ctx, input, station, callsign); ok {
			menu.Items = append(menu.Items, item)
		}
	}
	if here && state.Clearance == nil {
		request := station + ", " + callsign + ", request IFR clearance"
		if filed, found := m.filed(ctx, input); found && strings.TrimSpace(filed.Destination) != "" {
			// Said the way the clearance limit is: CYYZ is "Charlie Yankee
			// Yankee Zulu", never four letters for the voice to run together.
			request += " to " + spokenIdentifier(filed.Destination).In(contract.LanguageEnglish)
		}
		menu.Items = append(menu.Items,
			contract.MenuItem{Key: menuClearance, Label: "IFR clearance", Sentence: request,
				Datalink: m.datalinkClearance(ctx, input)},
			contract.MenuItem{Key: menuVFR, Label: "VFR departure",
				Sentence: station + ", " + callsign + ", request VFR departure"},
		)
	}
	filed, _ := m.filed(ctx, input)
	menu.Items = append(menu.Items, m.questionItems(ctx, state, input, filed, station, callsign)...)
	menu.Items = append(menu.Items, contract.MenuItem{
		Key: menuRadioCheck, Label: "Radio check",
		Sentence: station + ", " + callsign + ", radio check",
	})
	return menu
}

// pressed is the act a pressed item stands for, when Delivery still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (hearing, bool) {
	menu := m.menu(ctx, state, input)
	item, ok := menu.Pressed(input.Transcript)
	if !ok {
		return hearing{}, false
	}
	act := judgement{Confidence: 1, Slots: contract.Slots{}}
	switch {
	case item.Readback:
		act.Intent = intentReadback
	case item.Key == menuClearance:
		act.Intent = intentClearanceRequest
	case item.Key == menuVFR:
		act.Intent = intentVFRRequest
		act.Slots["vfr"] = string(VFRDeparting)
	case item.Key == menuRadioCheck:
		act.Intent = intentRadioCheck
	case strings.HasPrefix(item.Key, menuSID):
		// The departure the pilot picked, by its published name, or none.
		act.Intent = intentDepartureRequest
		act.Slots["departure"] = strings.TrimPrefix(item.Key, menuSID)
	case item.Key == contract.SayAgainKey || strings.HasPrefix(item.Key, contract.AskPrefix):
		// Answered from the sheet where every unplaced call goes.
		act.Intent = intentOffProcedure
	default:
		return hearing{}, false
	}
	return hearing{Act: act, Unsure: 1}, true
}
