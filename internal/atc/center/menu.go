package center

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Center by pressing a button
// (docs/architecture/pilot-menu.md). A press of one Center still offers is the
// act it names, understood without a model.
const (
	menuCheckIn     = "check_in"
	menuLevel       = "level"
	menuRadioCheck  = "radio_check"
	transitionLevel = 18000
)

// Menu is the calls Center would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	menu, _ := m.menu(ctx, state, turn.Input)
	if text, owed := owedReadback(state); owed && !owedHeard(state, text) {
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
	station := contract.PilotStationName(ctx, input.Station, m.airports, "Center")

	if phrase, owed := owedPhrase(state); owed {
		item := readback.Item(readback.Instruction{Text: phrase.Text, Spoken: heardIn(input, phrase.Words())}, callsign)
		contract.Offer(&menu, acts, item, intentReadback, nil)
	}
	ownship := input.World.Ownship
	altitude := contract.HundredsOfFeet(ownship.ReadoutFt(ownship.AltitudeFtMSL >= transitionLevel))
	identified := state.IdentifiedBy != "" && state.IdentifiedBy == input.Station.ID
	if !identified && state.HandedTo == "" {
		sentence := station + ", " + callsign
		slots := contract.Slots{}
		if altitude > 0 {
			sentence += ", " + pilotLevel(altitude)
			slots["altitude_ft"] = fmt.Sprint(altitude)
		}
		offer(menuCheckIn, "Check in", sentence, intentCheckIn, slots)
	}
	if identified && state.HandedTo == "" {
		// The pilot picks the level: the one set in the cockpit and the one
		// filed first, then each level either side that is right for the
		// direction of flight, nearest first.
		var options []choiceOption
		for _, level := range m.levelChoices(ctx, input, altitude) {
			verb := "climb to "
			if level < altitude {
				verb = "descent to "
			}
			options = append(options, choiceOption{
				Key: fmt.Sprintf("%s:%d", menuLevel, level), Label: levelLabel(level),
				Sentence: station + ", " + callsign + ", request " + verb + pilotLevel(level),
				Act:      intentAltitudeRequest, Slots: contract.Slots{"altitude_ft": fmt.Sprint(level)},
			})
		}
		if item, ok := contract.Choose(menuLevel, "Altitude", options, acts); ok {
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

// owedHeard reports whether the instruction owed back has played in the
// cockpit (contract.Menu.WithoutReadback).
func owedHeard(state State, text string) bool {
	switch {
	case state.DirectClearance != nil && state.DirectClearance.Text == text:
		return state.DirectClearance.Heard
	case state.ArrivalClearance != nil && state.ArrivalClearance.Text == text:
		return state.ArrivalClearance.Heard
	case state.Assigned != nil && state.Assigned.Text == text:
		return state.Assigned.Heard
	default:
		return true
	}
}

// owedReadback is the instruction the pilot owes back, chosen in the order
// Center's readback dispatches a pilot's readback to its checks.
func owedReadback(state State) (string, bool) {
	phrase, owed := owedPhrase(state)
	return phrase.Text, owed
}

// owedPhrase is the instruction owed back, in every language it was said in.
func owedPhrase(state State) (contract.Phrase, bool) {
	unread := func(instruction *Instruction) bool {
		return instruction != nil && !instruction.ReadBack && strings.TrimSpace(instruction.Text) != ""
	}
	assignedRead := state.Assigned == nil || state.Assigned.ReadBack
	switch {
	case unread(state.DirectClearance) && state.LastIssued == state.DirectClearance.ID:
		return state.DirectClearance.Phrase, true
	case unread(state.ArrivalClearance) &&
		(state.LastIssued == state.ArrivalClearance.ID || assignedRead):
		return state.ArrivalClearance.Phrase, true
	case assignedRead && unread(state.DirectClearance):
		return state.DirectClearance.Phrase, true
	case !assignedRead && strings.TrimSpace(state.Assigned.Text) != "":
		return state.Assigned.Phrase, true
	default:
		return contract.Phrase{}, false
	}
}

// wantedLevels is what the pilot would ask for that differs from the level
// they are at: the level they filed, and the one set in the altitude window.
func (m *Module) wantedLevels(ctx context.Context, input contract.Input, altitude int) []int {
	var levels []int
	add := func(feet float64) {
		level := contract.HundredsOfFeet(feet)
		if level <= 0 || math.Abs(float64(level-altitude)) < 500 {
			return
		}
		if slices.Contains(levels, level) {
			return
		}
		levels = append(levels, level)
	}
	if cockpit := input.World.Ownship.Cockpit; cockpit != nil && cockpit.SelectedAltitudeFt != nil {
		add(*cockpit.SelectedAltitudeFt)
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			add(plan.CruiseAltitudeFt)
		}
	}
	return levels
}

// pilotLevel is a level as a pilot writes it in a call.
func pilotLevel(feet int) string {
	if feet >= transitionLevel {
		return fmt.Sprintf("flight level %03d", feet/100)
	}
	return fmt.Sprintf("%d feet", feet)
}

func levelLabel(feet int) string {
	if feet >= transitionLevel {
		return fmt.Sprintf("FL%03d", feet/100)
	}
	return fmt.Sprintf("%d ft", feet)
}

// choiceOption is one value a choice offers, and the call it makes.
type choiceOption = contract.Choice[intent]

// levelChoices are the levels offered, ranked: what the pilot wants, then
// every level within a few thousand feet that is right for the direction of
// flight, nearest first and climbs before descents.
func (m *Module) levelChoices(ctx context.Context, input contract.Input, altitude int) []int {
	levels := m.wantedLevels(ctx, input, altitude)
	if altitude <= 0 {
		return levels
	}
	course := m.courseOfFlight(ctx, input)
	have := map[int]bool{}
	for _, level := range levels {
		have[level] = true
	}
	base := int(math.Round(float64(altitude)/1000)) * 1000
	var nearby []int
	for step := 1000; step <= 8000 && len(levels)+len(nearby) < contract.MaxOptions; step += 1000 {
		for _, level := range []int{base + step, base - step} {
			if level < 2000 || have[level] || math.Abs(float64(level-altitude)) < 500 ||
				wrongDirection(level, course) {
				continue
			}
			have[level] = true
			nearby = append(nearby, level)
		}
	}
	// Chosen nearest first, then read high to low like an altimeter tape.
	if room := contract.MaxOptions - len(levels); len(nearby) > room {
		nearby = nearby[:room]
	}
	sort.Sort(sort.Reverse(sort.IntSlice(nearby)))
	return append(levels, nearby...)
}

// pressed is the act a pressed item stands for, when Center still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (judgement, bool) {
	if input.Transcript == nil || input.Transcript.Selection == nil {
		return judgement{}, false
	}
	_, acts := m.menu(ctx, state, input)
	act, ok := acts[input.Transcript.Selection.Key]
	return act, ok
}
