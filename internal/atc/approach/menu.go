package approach

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What a pilot can say to Approach by pressing a button
// (docs/architecture/pilot-menu.md). A press of one Approach still offers is
// the act it names, understood without a model.
const (
	menuCheckIn     = "check_in"
	menuFieldSight  = "field_in_sight"
	menuLeaderSight = "traffic_in_sight"
	menuILS         = "request_ils"
	menuRNAV        = "request_rnav"
	menuDescent     = "descent"
	menuMissed      = "missed_approach"
	menuRadioCheck  = "radio_check"
	menuTaxi        = "request_taxi"
	// menuUnable is the pilot who cannot fly the approach just cleared: too high, or
	// past where it begins.
	menuUnable = "unable_approach"
	// menuNotAuthorised is the pilot not approved for an RNP AR approach.
	menuNotAuthorised = "not_authorised"
	transitionLevel   = 18000
)

// Menu is the calls Approach would take now, most expected first.
func (m *Module) Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Menu{}, err
	}
	if !state.Identified && m.departureOfThisField(ctx, turn.Input) {
		// Departure's to call (departures.go): nothing here to press.
		return contract.Menu{}, nil
	}
	menu, _ := m.menu(ctx, state, turn.Input)
	if text, owed := owedReadback(state); owed && !owedHeard(state, text) {
		menu = menu.WithoutReadback()
	}
	// The call after a hand-off: "with you". Offered only while the
	// aircraft is not identified, which is exactly when a pilot makes it.
	// Otherwise whatever the menu itself marked (the field, where this
	// position asked for it) stands.
	if menu.Lists(menuCheckIn) {
		return menu.Expecting(menuCheckIn), nil
	}
	if menu.Lists(menuTaxi) {
		return menu.Expecting(menuTaxi), nil
	}
	if state.MissedPending && menu.Lists(menuMissed) {
		return menu.Expecting(menuMissed), nil
	}
	return menu, nil
}

func (m *Module) menu(ctx context.Context, state State, input contract.Input) (contract.Menu, map[string]judgement) {
	acts := map[string]judgement{}
	var menu contract.Menu
	offer := contract.Offering(&menu, acts)
	callsign := strings.TrimSpace(input.Flight.Callsign)
	station := contract.PilotStationName(ctx, input.Station, m.airports, "Approach")

	down := landed(input)
	if phrase, owed := owedPhrase(state); owed && !down {
		item := readback.Item(readback.Instruction{Text: phrase.Text, Spoken: heardIn(input, phrase.Words())}, callsign)
		contract.Offer(&menu, acts, item, intentReadback, nil)
	}
	ownship := input.World.Ownship
	altitude := contract.HundredsOfFeet(ownship.ReadoutFt(ownship.AltitudeFtMSL >= transitionLevel))
	handed := state.HandedTo != ""
	switch {
	case down:
		// Nothing about an approach is for an aircraft that has landed.
		if m.offersTaxi(ctx, state, input) {
			offer(menuTaxi, "Request taxi",
				station+", "+callsign+", request taxi", intentOffProcedure, nil)
		}
	case handed:
	case !state.Identified:
		sentence := station + ", " + callsign
		slots := contract.Slots{}
		if altitude > 0 {
			sentence += ", " + levelWords(altitude)
			slots["altitude_ft"] = fmt.Sprint(altitude)
		}
		offer(menuCheckIn, "Check in", sentence, intentCheckIn, slots)
	case state.MissedPending && !ownship.OnGround:
		// Handed back by the tower after going around, and already identified:
		// the call is the missed approach, which this position is waiting for
		// to sequence the aircraft again. An AI arrival makes only the calls
		// expected of it, so this has to be offered.
		sentence := station + ", " + callsign + ", missed approach"
		if altitude > 0 {
			sentence += ", " + levelWords(altitude)
		}
		offer(menuMissed, "Missed approach", sentence, intentMissedApproach, nil)
	case state.Approach == nil:
		runways := m.runwayChoices(ctx, state, input)
		// The published approaches, as one choice: the runway in use's first.
		var published []choiceOption
		if field, issue := m.field(ctx, input); issue == "" {
			seen := map[string]bool{}
			for _, runway := range runways {
				for _, procedure := range field.Approaches(runway) {
					name := approachName(procedure)
					label := name + " " + runway
					if runway == "" || seen[label] || procedure.Approach == "" {
						continue
					}
					seen[label] = true
					published = append(published, choiceOption{
						Key: "approach:" + procedure.Ident + ":" + runway, Label: label,
						Sentence: station + ", " + callsign + ", request " + name + " approach runway " + runway,
						Act:      intentApproachRequest,
						Slots:    contract.Slots{"approach": string(procedure.Approach), "runway": runway, "ident": procedure.Ident},
					})
				}
			}
		}
		if item, ok := contract.Choose("approach", "Approach", published, acts); ok {
			menu.Items = append(menu.Items, item)
		}
		for _, runway := range runways {
			// One button per runway only where nothing says which is in use:
			// a call answered "say runway" cannot be answered by button.
			suffix, said, slots := "", "", func() contract.Slots { return contract.Slots{} }
			if runway != "" {
				said = " runway " + runway
				if len(runways) > 1 {
					suffix = ":" + runway
				}
				slots = func() contract.Slots { return contract.Slots{"runway": runway} }
			}
			if len(published) == 0 {
				// A field whose procedures this console does not hold: the
				// two a pilot most often flies.
				for _, kind := range []struct {
					key, label string
					approach   contract.ApproachKind
				}{
					{menuILS, "ILS", contract.ApproachILS},
					{menuRNAV, "RNAV", contract.ApproachRNAV},
				} {
					approachSlots := slots()
					approachSlots["approach"] = string(kind.approach)
					offer(kind.key+suffix, kind.label+said, station+", "+callsign+", request "+kind.label+" approach"+said,
						intentApproachRequest, approachSlots)
				}
			}
			offer(menuFieldSight+suffix, "Field in sight"+said,
				station+", "+callsign+", field in sight"+said, intentFieldInSight, slots())
		}
		// The field is what this position asked the pilot to report where it
		// holds no instrument approach for the runway, or the weather is
		// visual. It is expected only near the field, where a pilot could see
		// it, or once this position has pointed the field out by clock and
		// distance and asked for it.
		if len(runways) > 0 && !state.FieldInSight {
			field, issue := m.field(ctx, input)
			pointedOut := state.Vectoring != nil && state.Vectoring.Visual && state.Vectoring.PointedOut
			fieldPosition := field.Position()
			near := issue == "" && (pointedOut || fieldPosition.DistanceNM(ownship.Position()) <= fieldSightNM)
			if near && (len(published) == 0 || m.visualExpected(ctx, state, input, field, state.Runway)) {
				key := menuFieldSight
				if len(runways) > 1 && runways[0] != "" {
					key += ":" + runways[0]
				}
				menu = menu.Expecting(key)
			}
		}
		if state.Vectoring != nil && state.Vectoring.LeaderID != "" {
			// The arrival ahead was called as the traffic to follow.
			offer(menuLeaderSight, "Traffic in sight",
				station+", "+callsign+", traffic in sight", intentTrafficInSight, nil)
		}
		if level, wanted := descentWanted(ownship, altitude); wanted {
			offer(menuDescent, "Request "+levelLabel(level),
				station+", "+callsign+", request descent to "+levelWords(level),
				intentDescentRequest, contract.Slots{"altitude_ft": fmt.Sprint(level)})
		}
	case !ownship.OnGround:
		if !state.Approach.ReadBack || m.stillUnable(ctx, state, input) {
			offer(menuUnable, "Unable approach",
				station+", "+callsign+", unable the approach", intentUnableApproach, nil)
		}
		if state.Approach.ReadBack {
			offer(menuMissed, "Missed approach",
				station+", "+callsign+", missed approach", intentMissedApproach, nil)
		}
	}
	if join, procedure, runway, ok := m.directChoice(ctx, state, input); ok && !handed && !down {
		name := approachName(procedure)
		offer("direct:"+join.fix+":"+procedure.Ident, "Direct "+join.fix, station+", "+callsign+", request direct "+join.fix+" for the "+name+" approach runway "+runway,
			intentApproachRequest, contract.Slots{"approach": string(procedure.Approach), "runway": runway, "ident": procedure.Ident, "direct": join.fix})
	}
	if state.Identified && !handed && !down && !state.Unauthorised && m.needsAuthorisation(ctx, state, input) {
		offer(menuNotAuthorised, "Unable RNP AR", station+", "+callsign+", unable RNP AR approach, not approved",
			intentApproachRequest, contract.Slots{"not_authorised": "yes"})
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

// directChoice is the fix an arrival could ask to go direct to now. Only for
// one with an arrival to fly: any other is given it without asking.
func (m *Module) directChoice(ctx context.Context, state State, input contract.Input) (directJoin, contract.Procedure, string, bool) {
	if !state.Identified || state.Approach != nil || state.FieldInSight || state.MissedPending {
		return directJoin{}, contract.Procedure{}, "", false
	}
	field, issue := m.field(ctx, input)
	if issue != "" || !m.flyingArrival(ctx, state, input, field) {
		return directJoin{}, contract.Procedure{}, "", false
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if !expecting {
		return directJoin{}, contract.Procedure{}, "", false
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	if !drawn {
		return directJoin{}, contract.Procedure{}, "", false
	}
	join, joins := m.directToFix(ctx, input, f, procedure, runway, "")
	return join, procedure, runway, joins
}

// needsAuthorisation is an arrival cleared for, or told to expect, an approach
// with a curved final, which its pilot may not be approved to fly.
func (m *Module) needsAuthorisation(ctx context.Context, state State, input contract.Input) bool {
	if state.Approach != nil && state.Approach.ReadBack {
		return false
	}
	procedure, _, found := m.inPlay(ctx, state, input)
	return found && curvedFinal(procedure)
}

// fieldSightNM is how near the field an arrival is before it is expected to
// report it in sight. Beyond it the call is still offered, for a pilot who
// does have it, but nothing expects it.
const fieldSightNM = 15.0

// runwayChoices is the runway a call would name: the one this position already
// holds for the aircraft, or the one in use, or, where nothing says, every end
// the field publishes. A blank entry offers the call without a runway.
func (m *Module) runwayChoices(ctx context.Context, state State, input contract.Input) []string {
	if state.Runway != "" {
		return []string{state.Runway}
	}
	if runway, known := m.runwayInUse(ctx, input); known {
		return []string{runway}
	}
	var ends []string
	if m.surfaces != nil && input.Station.Facility != "" {
		if surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility); err == nil && found {
			for _, runway := range surface.Runways {
				for _, end := range runway.Ends {
					if ident := strings.TrimSpace(end.Ident); ident != "" {
						ends = append(ends, ident)
					}
				}
			}
		}
	}
	if len(ends) == 0 {
		return []string{""}
	}
	return ends
}

// owedHeard reports whether the instruction owed back has played in the
// cockpit (contract.Menu.WithoutReadback).
func owedHeard(state State, text string) bool {
	switch {
	case state.Assigned != nil && state.Assigned.Text == text:
		return state.Assigned.Heard
	case state.Approach != nil && state.Approach.Text == text:
		return state.Approach.Heard
	default:
		return true
	}
}

// owedReadback is the instruction the pilot owes back, worded exactly as each
// of Approach's readback checks words it, in the order it dispatches them.
func owedReadback(state State) (string, bool) {
	phrase, owed := owedPhrase(state)
	return phrase.Text, owed
}

// owedPhrase is the instruction owed back, in every language it was said in.
func owedPhrase(state State) (contract.Phrase, bool) {
	switch {
	case state.Assigned != nil && !state.Assigned.ReadBack && strings.TrimSpace(state.Assigned.Text) != "":
		return state.Assigned.Phrase, true
	case state.Approach != nil && !state.Approach.ReadBack && strings.TrimSpace(state.Approach.Text) != "":
		return state.Approach.Phrase, true
	default:
		return contract.Phrase{}, false
	}
}

// descentWanted is the level set in the cockpit's altitude window when it is
// below the aircraft: what the pilot would ask to descend to.
func descentWanted(ownship contract.AircraftState, altitude int) (int, bool) {
	if ownship.Cockpit == nil || ownship.Cockpit.SelectedAltitudeFt == nil {
		return 0, false
	}
	level := contract.HundredsOfFeet(*ownship.Cockpit.SelectedAltitudeFt)
	return level, level > 0 && level < altitude-200
}

// levelWords is a level as a pilot writes it in a call.
func levelWords(feet int) string {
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

// pressed is the act a pressed item stands for, when Approach still offers it.
func (m *Module) pressed(ctx context.Context, state State, input contract.Input) (judgement, bool) {
	if input.Transcript == nil || input.Transcript.Selection == nil {
		return judgement{}, false
	}
	_, acts := m.menu(ctx, state, input)
	act, ok := acts[input.Transcript.Selection.Key]
	return act, ok
}
