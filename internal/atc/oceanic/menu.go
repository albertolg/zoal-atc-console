package oceanic

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Oceanic by pressing a button
// (docs/architecture/pilot-menu.md). A press of one Oceanic still offers is
// the act it names, understood without a model.
const (
	menuPosition    = "position_report"
	menuLevel       = "level"
	menuRadioCheck  = "radio_check"
	transitionLevel = 18000
)

// Menu is the calls Oceanic would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	menu, _ := m.menu(ctx, state, turn.Input)
	if level := state.Assigned; level != nil && !level.ReadBack && !level.Heard {
		menu = menu.WithoutReadback()
	}
	if state.Reports == 0 {
		// The first report entering the area is the call a pilot makes.
		menu = menu.Expecting(menuPosition)
	}
	return menu, nil
}

func (m *Module) menu(ctx context.Context, state State, input contract.Input) (contract.Menu, map[string]judgement) {
	acts := map[string]judgement{}
	var menu contract.Menu
	offer := contract.Offering(&menu, acts)
	callsign := strings.TrimSpace(input.Flight.Callsign)
	station := contract.PilotStationName(ctx, input.Station, nil, "Oceanic")

	if level := state.Assigned; level != nil && !level.ReadBack && strings.TrimSpace(level.Text) != "" {
		item := readback.Item(readback.Instruction{Text: level.Text, Spoken: heardIn(input, level.words())}, callsign)
		contract.Offer(&menu, acts, item, intentReadback, nil)
	}
	ownship := input.World.Ownship
	altitude := contract.HundredsOfFeet(ownship.ReadoutFt(ownship.AltitudeFtMSL >= transitionLevel))
	plan, filed := contract.FlightPlan{}, false
	if m.plans != nil {
		if found, ok, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && ok {
			plan, filed = found, true
		}
	}
	if state.HandedTo == "" {
		// A position report: the level, and the next point on the route
		// the aircraft has not reached, as the pilot reads it off the plan.
		sentence := station + ", " + callsign + ", position"
		slots := contract.Slots{}
		if altitude > 0 {
			sentence += ", " + pilotLevel(altitude)
			slots["altitude_ft"] = fmt.Sprint(altitude)
		}
		if next := nextFix(plan.Fixes, ownship); next != "" {
			sentence += ", next " + next
			slots["next_fix"] = next
		}
		offer(menuPosition, "Position report", sentence, intentPositionReport, slots)
		if state.Reports > 0 && altitude > 0 {
			// The pilot picks the level: the one filed first, then each
			// thousand feet either side of the one flown, nearest first.
			var levels []int
			if filed {
				if level := contract.HundredsOfFeet(plan.CruiseAltitudeFt); level > 0 && math.Abs(float64(level-altitude)) >= 500 {
					levels = append(levels, level)
				}
			}
			base := int(math.Round(float64(altitude)/1000)) * 1000
			for step := 1000; step <= 4000; step += 1000 {
				for _, level := range []int{base + step, base - step} {
					if level != base && (len(levels) == 0 || levels[0] != level) {
						levels = append(levels, level)
					}
				}
			}
			var options []choiceOption
			for _, level := range levels {
				options = append(options, choiceOption{
					Key: fmt.Sprintf("%s:%d", menuLevel, level), Label: levelLabel(level),
					Sentence: station + ", " + callsign + ", request " + pilotLevel(level),
					Act:      intentLevelRequest, Slots: contract.Slots{"altitude_ft": fmt.Sprint(level)},
				})
			}
			if item, ok := contract.Choose(menuLevel, "Altitude", options, acts); ok {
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
	menu.NextFrequencyHz = state.HandedFrequencyHz
	return menu, acts
}

// nextFix is the first filed point ahead of the aircraft: within ninety
// degrees of its heading, taken in the order they were filed.
func nextFix(fixes []contract.Fix, ownship contract.AircraftState) string {
	here := ownship.Position()
	for _, fix := range fixes {
		ident := strings.TrimSpace(fix.Ident)
		if ident == "" {
			continue
		}
		off := math.Abs(math.Mod(here.BearingTo(fix.Position())-ownship.HeadingDeg+540, 360) - 180)
		if off <= 90 && here.DistanceNM(fix.Position()) > 1 {
			return ident
		}
	}
	return ""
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

// pressed is the act a pressed item stands for, when Oceanic still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (judgement, bool) {
	if input.Transcript == nil || input.Transcript.Selection == nil {
		return judgement{}, false
	}
	_, acts := m.menu(ctx, state, input)
	act, ok := acts[input.Transcript.Selection.Key]
	return act, ok
}
