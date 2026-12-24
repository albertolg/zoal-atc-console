package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft in an emergency.
//
// Into Chicago a mayday to Approach was told "stand by" and then "no
// information", and Departure had no act for one either: every role but Delivery
// and Ground stood a pilot in distress by while it reasoned about what they
// meant. FAA JO 7110.65 10-2-1 starts assistance "as soon as enough information
// has been obtained upon which to act", and the minimum is who, the nature of
// the emergency and the pilot's desires; the aircraft is known, so the rest is
// asked for. An aircraft in distress has priority (2-1-4), and nothing it says
// afterwards is stood by. An emergency code is an emergency whether or not
// anything was said (10-2-5e).
//
// Where an aircraft in an emergency wants to land, it goes to the controller
// who can land it: the field's Approach, or its Tower where it publishes no
// Approach, told by the handoff that the aircraft is in an emergency so it is
// worked with priority from its first call. That is a frequency change in an
// emergency, which 10-2-2 asks to be made only for a valid reason; a position
// that cannot vector an aircraft onto an approach handing it to the one that
// can is that reason.

// Emergency is an aircraft in distress or urgency.
type Emergency = contract.Emergency

type emergencyDeclared struct {
	Emergency Emergency `json:"emergency"`
}

// emergency answers mayday and pan-pan.
func (m *Module) emergency(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	declared := contract.DeclareEmergency(judged.Intent == intentDistress, judged.Slot("problem"), state.Emergency)
	state.Emergency = &declared
	if !m.landingNamed(ctx, state, input, judged) {
		return m.askWhereTo(ctx, rec, declared, input)
	}
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
	return m.landing(ctx, rec, state, input, judged)
}

// landingNamed reports that where the aircraft wants to land is in this call,
// or was in one before it.
func (m *Module) landingNamed(ctx context.Context, state State, input contract.Input, judged judgement) bool {
	return judged.Slot("airport") != "" || judged.Slot("runway") != "" || state.Emergency.Airport != "" ||
		m.saidAirport(ctx, state, input, judged) != ""
}

// askWhereTo acknowledges an emergency that has named nowhere to land, and asks
// for what is missing.
func (m *Module) askWhereTo(ctx context.Context, rec *recorder, declared Emergency, input contract.Input) (contract.Outcome, error) {
	if declared.Distress && declared.Offered == "" {
		// Nobody has said where, so the nearest field that can take the
		// aircraft is offered; choosing is still the pilot's (#1387).
		landingFields := m.landingFields()
		if field, found := landingFields.Nearest(ctx, input.World.Ownship); found {
			declared.Offered = field.ICAO
			rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
			return rec.speak(input, contract.CategoryEmergencyAssistance, address(input.Flight.Callsign, joined(", ",
				emergencyClause(input, declared), line("nearest_airport", "airport", airportName(field)),
				whereIs(input, field), line("say"+emergencyAsk(declared)))))
		}
	}
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
	return rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, emergencyRoger(declared, emergencyAsk(declared))))
}

// emergencyAsk is what is still to be asked of an aircraft that has not said
// where it is going: what is wrong, or, where that is known, what it intends.
func emergencyAsk(emergency Emergency) string {
	if emergency.Problem == "" {
		return "_nature"
	}
	return "_intentions"
}

// emergencyRoger is the emergency acknowledged by its name, and what is asked
// after it: nothing, "_intentions" or "_nature".
func emergencyRoger(emergency Emergency, ask string) contract.Words {
	if emergency.Distress {
		return line("roger_mayday" + ask)
	}
	return line("roger_pan" + ask)
}

// emergencyIntentions answers anything an aircraft in an emergency says that
// is not an act: what is wanted from them is what they intend.
func emergencyIntentions(rec *recorder, input contract.Input) (contract.Outcome, error) {
	return rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, line("roger_intentions")))
}

// emergencySquawk asks once about code 7700.
func emergencySquawk(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Emergency != nil || input.World.Ownship.SquawkCode != 7700 {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: Emergency{Distress: true, Squawk: true}})
	outcome, err := rec.speak(input, contract.CategoryEmergencyAssistance,
		address(input.Flight.Callsign, line("squawking_emergency")))
	return outcome, true, err
}

// How close to a field its approach control, and its tower where it has none,
// is named to an aircraft in an emergency: near enough to be heard there.
const (
	emergencyApproachNM = 50
	emergencyTowerNM    = 20
)

// landing sends an aircraft in an emergency to the field it wants to land at:
// the one it named, or, where it named none, the one it has just left.
//
// Every emergency used to be sent to this position's own Approach, whatever
// field the pilot had named, and told a frequency and no direction (#1389). It
// is cleared to the field and told where it is, and the field's controller is
// named once it is close enough to be heard there. Until then it stays here,
// and the handoff to the centre carries the emergency and the field.
func (m *Module) landing(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Emergency == nil {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, line("roger")))
	}
	icao, named := m.wantedField(ctx, state, input, judged)
	if icao == "" && named {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, line("say_airport")))
	}
	if icao == "" {
		icao = input.Station.Facility
	}
	emergency := *state.Emergency
	emergency.Airport = icao
	if emergency != *state.Emergency {
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: emergency})
	}

	parts := []contract.Words{emergencyClause(input, emergency)}
	near := func(float64) bool { return true }
	ownshipPosition := input.World.Ownship.Position()
	if m.airports != nil && ownshipPosition.Usable() {
		if field, found, err := m.airports.Airport(ctx, icao); err == nil && found {
			direct := line("cleared_direct_airport", "airport", airportName(field))
			if m.standard(ctx, input) == contract.StandardCanada {
				direct = line("proceed_direct", "fix", airportName(field))
			}
			if !m.landingDirectClears(ctx, state, input, field) {
				// Told where it is, and not cleared straight over the ground
				// between.
				direct = airportName(field)
			}
			parts = append(parts, direct, whereIs(input, field))
			away := see(input.World.Ownship, field.LatitudeDeg, field.LongitudeDeg).DistanceNM
			near = func(miles float64) bool { return away <= miles }
		}
	}
	to, reachable := m.landingPosition(ctx, icao, near)
	if !reachable {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, then(joined(", ", parts...), ".")))
	}
	handed := handedOff{To: to.Role, Station: to.ID, FrequencyHz: to.FrequencyHz}
	words := address(callsign, then(joined(", ", parts...), "."))
	sameChannel := to.FrequencyHz == input.Station.FrequencyHz
	if !sameChannel {
		var position any = spokenPosition(to)
		if icao == input.Station.Facility {
			position = line("position_approach")
			if to.Role == contract.RoleTower {
				position = line("position_tower")
			}
		}
		words = address(callsign, joined(", ", append(parts, line("contact_on",
			"position", position, "frequency", frequency(to.FrequencyHz, m.standard(ctx, input))))...))
		said := contract.PhraseOf(words)
		handed.Words, handed.Said = said.Text, said.Said
	}
	rec.Add(eventHandedOff, handed)
	rec.coordinate(coordinationHandoff, to.Role, to.ID, handoff{
		Callsign: callsign, Runway: judged.Slot("runway"), SameChannel: sameChannel,
		Emergency: emergency.Label(), Problem: emergency.Problem, EmergencyAirport: icao,
	})
	return rec.speak(input, contract.CategoryEmergencyAssistance, words)
}

// toLandingField hands an aircraft going to land in an emergency to the field's
// controller once it has come close enough to be heard there.
func (m *Module) toLandingField(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	own := input.World.Ownship
	ownPosition := own.Position()
	if !diverting(state) || state.HandedTo != "" || alertUnanswered(state, input) ||
		m.airports == nil || !ownPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	field, found, err := m.airports.Airport(ctx, state.Emergency.Airport)
	if err != nil || !found {
		return contract.Outcome{}, false, nil
	}
	away := see(own, field.LatitudeDeg, field.LongitudeDeg).DistanceNM
	to, reachable := m.landingPosition(ctx, field.ICAO, func(miles float64) bool { return away <= miles })
	if !reachable {
		return contract.Outcome{}, false, nil
	}
	var words contract.Words
	if to.FrequencyHz != input.Station.FrequencyHz {
		words = contactWords(input.Flight.Callsign, spokenPosition(to), to.FrequencyHz, m.standard(ctx, input))
	}
	outcome, err := m.transferTo(rec, state, input, to, words)
	return outcome, true, err
}

// wantedField is the field a call in an emergency names, the one already held
// where it names none, and whether it named one at all.
func (m *Module) wantedField(ctx context.Context, state State, input contract.Input, judged judgement) (string, bool) {
	if icao := m.saidAirport(ctx, state, input, judged); icao != "" {
		return icao, true
	}
	said := judged.Slot("airport")
	if !contract.NamesAirport(said) {
		if said != "" && !strings.Contains(strings.ToLower(said), "departure") && state.Emergency.Offered != "" {
			// "The nearest airport": the one offered.
			return state.Emergency.Offered, true
		}
		return state.Emergency.Airport, false
	}
	if own, _ := m.field(ctx, input); contract.SharesAirportName(said, own.Name+" "+own.City) {
		return input.Station.Facility, true
	}
	landingFields := m.landingFields()
	return landingFields.Named(ctx, said, input.World.Ownship), true
}

// landingPosition is who lands an aircraft at a field: its Approach, or its
// Tower where it publishes none, once the field is near enough to hear it.
func (m *Module) landingPosition(ctx context.Context, icao string, near func(miles float64) bool) (contract.StationView, bool) {
	if m.stations == nil {
		return contract.StationView{}, false
	}
	positions, err := m.stations.At(ctx, icao)
	if err != nil {
		return contract.StationView{}, false
	}
	for _, position := range positions {
		if position.Role == contract.RoleApproach && position.FrequencyHz != 0 {
			return position, near(emergencyApproachNM)
		}
	}
	for _, position := range positions {
		if position.Role == contract.RoleTower && position.FrequencyHz != 0 {
			return position, near(emergencyTowerNM)
		}
	}
	return contract.StationView{}, false
}

// landingFields finds fields for an aircraft in an emergency.
func (m *Module) landingFields() contract.LandingFields {
	return contract.LandingFields{Airports: m.airports, Nearby: m.nearby, Surfaces: m.surfaces,
		Fixes: m.fixes, Wake: m.wake, Sizes: m.sizes}
}

// saidAirport is the airport an aircraft in an emergency named by its
// identifier, in the airport slot or spelled out. Empty where it named none.
func (m *Module) saidAirport(ctx context.Context, state State, input contract.Input, judged judgement) string {
	said := contract.SaidField{Slots: []string{judged.Slot("airport")}, From: input.World.Ownship.Position()}
	if state.Emergency != nil {
		said.Held = state.Emergency.Airport
	}
	if input.Transcript != nil {
		said.Transcript = input.Transcript.Text
	}
	landingFields := m.landingFields()
	return landingFields.Identified(ctx, said)
}

// diverting reports an aircraft in an emergency going to land. Nothing is
// planned for its filed departure any more.
func diverting(state State) bool { return state.Emergency != nil && state.Emergency.Airport != "" }

// emergencyClause acknowledges the emergency by its name in the call that
// declares it, and as "roger" after that.
func emergencyClause(input contract.Input, emergency Emergency) contract.Words {
	if input.Transcript != nil {
		said := strings.ToLower(input.Transcript.Text)
		switch {
		case emergency.Distress && strings.Contains(said, "mayday"):
			return line("roger_mayday_clause")
		case !emergency.Distress && strings.Contains(said, "pan"):
			return line("roger_pan_clause")
		}
	}
	return line("roger_clause")
}

// airportName is a field as it is said: its city, or its name where it
// publishes none.
func airportName(field contract.Airport) contract.Words {
	name := strings.TrimSpace(field.City)
	if name == "" {
		name = strings.TrimSpace(field.Name)
	}
	if name == "" {
		name = contract.SpellOut(field.ICAO)
	}
	return line("airport", "name", name)
}

// whereIs is a field's clock position and distance from the aircraft.
func whereIs(input contract.Input, field contract.Airport) contract.Words {
	where := see(input.World.Ownship, field.LatitudeDeg, field.LongitudeDeg)
	return line("airport_position", "clock", clockWords(where.Clock), "distance", spokenDistance(where.DistanceNM))
}
