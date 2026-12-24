package departure

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Departure by pressing a button
// (docs/architecture/pilot-menu.md). A press of one Departure still offers is
// the act it names, understood without a model.
const (
	menuCheckIn    = "check_in"
	menuClimb      = "climb"
	menuRadioCheck = "radio_check"
)

// Menu is the calls Departure would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	if !state.Identified && m.arrivalForApproach(ctx, state, turn.Input) {
		// Approach's to call (arrivals.go): nothing here to press.
		return contract.Menu{}, nil
	}
	menu, _ := m.menu(ctx, state, turn.Input)
	if said, waiting := outstanding(state); waiting && !outstandingHeard(state, said.id) {
		menu = menu.WithoutReadback()
	}
	// The call after a hand-off: "with you". Offered only while the
	// aircraft is not identified, which is exactly when a pilot makes it.
	return menu.Expecting(menuCheckIn), nil
}

func (m *Module) menu(ctx context.Context, state State, input contract.Input) (contract.Menu, map[string]judgement) {
	acts := map[string]judgement{}
	var menu contract.Menu
	offer := contract.Offering(&menu, acts)
	callsign := strings.TrimSpace(input.Flight.Callsign)
	station := contract.PilotStationName(ctx, input.Station, m.airports, "Departure")

	if said, waiting := outstanding(state); waiting && strings.TrimSpace(said.text.Text) != "" {
		item := readback.Item(readback.Instruction{Text: said.text.Text, Spoken: heardIn(input, said.text.Words())}, callsign)
		contract.Offer(&menu, acts, item, intentReadback, nil)
	}
	ownship := input.World.Ownship
	if !state.Identified && state.HandedTo == "" {
		// The first call: where the aircraft is, which is what Departure
		// identifies it by. The altimeter's reading, as the pilot would say it.
		passing := contract.HundredsOfFeet(ownship.ReadoutFt(ownship.AltitudeFtMSL >= 18000))
		sentence := station + ", " + callsign
		slots := contract.Slots{}
		if passing > 0 {
			sentence += ", passing " + levelWords(passing)
			slots["passing_altitude_ft"] = fmt.Sprint(passing)
		}
		// Climbing to the level the aircraft was cleared to, which is what a
		// pilot says checking in: the altitude and the one climbing to. Out
		// of Seville on 30 November the button said "for flight level three
		// five zero", the altitude window's setting and the level to expect,
		// for an aircraft cleared to two four zero. The window is read only
		// where nothing here says what the clearance was; Departure checks
		// the level said against the strip either way.
		if climbing := m.checkInLevel(ctx, state, input); climbing > passing {
			sentence += " for " + levelWords(climbing)
			slots["altitude_ft"] = fmt.Sprint(climbing)
		}
		offer(menuCheckIn, "Check in", sentence, intentCheckIn, slots)
	}
	if state.Identified && state.HandedTo == "" {
		// The pilot picks the level: the one set in the cockpit and the one
		// filed first, then each thousand feet above what they have.
		var options []choiceOption
		for _, level := range m.climbChoices(ctx, state, input) {
			options = append(options, choiceOption{
				Key: fmt.Sprintf("%s:%d", menuClimb, level), Label: levelLabel(level),
				Sentence: station + ", " + callsign + ", request " + levelWords(level),
				Act:      intentAltitudeRequest, Slots: contract.Slots{"altitude_ft": fmt.Sprint(level)},
			})
		}
		if item, ok := contract.Choose(menuClimb, "Altitude", options, acts); ok {
			menu.Items = append(menu.Items, item)
		}
	}
	// Questions go where every unplaced call goes, and are answered there
	// from the sheet without a model.
	for _, item := range m.questionItems(ctx, state, input, station, callsign) {
		offer(item.Key, item.Label, item.Sentence, intentOffProcedure, nil)
	}
	offer(menuRadioCheck, "Radio check", station+", "+callsign+", radio check", intentRadioCheck, nil)
	menu.NextFrequencyHz = state.HandedFrequencyHz
	return menu, acts
}

// checkInLevel is the level a pilot checking in says they are climbing to:
// the strip's, then the one standing here, then the altitude window's.
func (m *Module) checkInLevel(ctx context.Context, state State, input contract.Input) int {
	if strip, found := m.cleared(ctx, input); found && strip.AltitudeFt > 0 {
		return strip.AltitudeFt
	}
	if level := clearedNow(state); level > 0 {
		return level
	}
	if cockpit := input.World.Ownship.Cockpit; cockpit != nil && cockpit.SelectedAltitudeFt != nil {
		return contract.HundredsOfFeet(*cockpit.SelectedAltitudeFt)
	}
	return 0
}

// outstandingHeard reports whether the instruction owed back has played in
// the cockpit (contract.Menu.WithoutReadback).
func outstandingHeard(state State, id string) bool {
	switch {
	case state.Climb != nil && state.Climb.ID == id:
		return state.Climb.Heard
	case state.Vector != nil && state.Vector.ID == id:
		return state.Vector.Heard
	case state.Speed != nil && state.Speed.ID == id:
		return state.Speed.Heard
	default:
		return true
	}
}

// wantedLevels is what the pilot would ask to climb to, above what they have:
// the level they filed, and the one set in the cockpit's altitude window.
func (m *Module) wantedLevels(ctx context.Context, state State, input contract.Input) []int {
	cleared := state.ClearedAltitudeFt
	var levels []int
	add := func(feet float64) {
		level := contract.HundredsOfFeet(feet)
		if level <= cleared || level <= 0 {
			return
		}
		if slices.Contains(levels, level) {
			return
		}
		levels = append(levels, level)
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			add(plan.CruiseAltitudeFt)
		}
	}
	if cockpit := input.World.Ownship.Cockpit; cockpit != nil && cockpit.SelectedAltitudeFt != nil {
		add(*cockpit.SelectedAltitudeFt)
	}
	return levels
}

// levelWords is a level as a pilot writes it in a call: a flight level from
// eighteen thousand, feet below.
func levelWords(feet int) string {
	if feet >= 18000 {
		return fmt.Sprintf("flight level %03d", feet/100)
	}
	return fmt.Sprintf("%d feet", feet)
}

func levelLabel(feet int) string {
	if feet >= 18000 {
		return fmt.Sprintf("FL%03d", feet/100)
	}
	return fmt.Sprintf("%d ft", feet)
}

// choiceOption is one value a choice offers, and the call it makes.
type choiceOption = contract.Choice[intent]

// climbChoices are the climbs offered: what the pilot wants, then each
// thousand feet above the higher of the cleared altitude and where the
// aircraft is.
func (m *Module) climbChoices(ctx context.Context, state State, input contract.Input) []int {
	levels := m.wantedLevels(ctx, state, input)
	have := map[int]bool{}
	for _, level := range levels {
		have[level] = true
	}
	floor := clearedNow(state)
	if here := contract.HundredsOfFeet(input.World.Ownship.AltitudeFtMSL); here > floor {
		floor = here
	}
	next := (floor/1000 + 1) * 1000
	for level := next; len(levels) < contract.MaxOptions && level <= next+12000; level += 1000 {
		if !have[level] {
			have[level] = true
			levels = append(levels, level)
		}
	}
	return levels
}

// pressed is the act a pressed item stands for, when Departure still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (judgement, bool) {
	if input.Transcript == nil || input.Transcript.Selection == nil {
		return judgement{}, false
	}
	_, acts := m.menu(ctx, state, input)
	act, ok := acts[input.Transcript.Selection.Key]
	return act, ok
}
