package center

import (
	"context"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft in an emergency.
//
// Into Chicago a mayday to Approach was told "stand by" and then "no
// information", and Center had no act for one either: every role but Delivery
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
	if m.landingNamed(ctx, state, input, judged) {
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
		return m.landing(ctx, rec, state, input, judged)
	}
	return m.askWhereTo(ctx, rec, declared, input)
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
		// Nobody has said where. A pilot with no engines should not have to
		// find the field as well as fly to it, so the nearest that can take the
		// aircraft is offered; choosing is still theirs (#1387).
		landingFields := m.landingFields()
		if field, found := landingFields.Nearest(ctx, input.World.Ownship); found {
			declared.Offered = field.ICAO
			rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: declared})
			return rec.speak(input, contract.CategoryEmergencyAssistance, address(input.Flight.Callsign, joined(", ",
				emergencyClause(input, declared),
				line("nearest_airport", "airport", line("airport", "name", m.fieldWords(ctx, field.ICAO))),
				m.whereIs(input, field), line("say"+emergencyAsk(declared)))))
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

// landing sends an aircraft in an emergency to the field it wants to land at:
// the airport it named, or, where it named none, the one it filed for.
//
// It is cleared there and told where it is, because that is what a pilot with
// no engines needs and it does not wait on anybody. DAL1561 was six miles up
// and a glide from Pueblo, and heard three questions and no direction. The
// field's controller is named once the aircraft is close enough to be heard on
// their frequency; until then it stays here and toApproach hands it on.
func (m *Module) landing(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Emergency == nil {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, line("roger")))
	}
	airport := m.saidAirport(ctx, state, input, judged)
	if airport == "" {
		var named bool
		airport, named = m.namedAirport(ctx, input, judged.Slot("airport"))
		if airport == "" && !named {
			airport = state.Emergency.Airport
		}
		if airport == "" && !named && judged.Slot("runway") == "" {
			// "We'll take that": the field they were offered. A runway with no
			// airport is one at the field they were already going to.
			airport = state.Emergency.Offered
		}
		if airport == "" && !named {
			if destination, _, filed := m.filed(ctx, input); filed {
				airport = destination
			}
		}
	}
	if airport == "" || m.airports == nil {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, line("say_airport")))
	}
	field, found, err := m.airports.Airport(ctx, airport)
	if err != nil || !found {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, line("say_airport")))
	}
	if state.Emergency.Airport != airport {
		emergency := *state.Emergency
		emergency.Airport = airport
		rec.Add(eventEmergencyDeclared, emergencyDeclared{Emergency: emergency})
		state.Emergency = &emergency
	}

	parts := []contract.Words{emergencyClause(input, *state.Emergency), m.directToField(ctx, input, field)}
	to, reachable := m.arrivalPosition(ctx, input, field)
	if !reachable {
		return rec.speak(input, contract.CategoryEmergencyAssistance, address(callsign, then(joined(", ", parts...), ".")))
	}
	sameChannel := to.FrequencyHz == input.Station.FrequencyHz
	words := address(callsign, then(joined(", ", parts...), "."))
	handed := handedOff{To: to.Role, Station: to.ID, From: input.Station.ID, FrequencyHz: to.FrequencyHz, At: input.Since()}
	if !sameChannel {
		words = address(callsign, joined(", ", append(parts,
			line("contact_on", "position", spokenPosition(m.calledAs(ctx, to)),
				"frequency", frequency(to.FrequencyHz, input.Station.Standard())))...))
		said := contract.PhraseOf(words)
		handed.Words, handed.Said = said.Text, said.Said
	}
	rec.Add(eventHandedOff, handed)
	// The receiver is told what every other handoff tells it: who sent the
	// aircraft, the level it was left at, and what it had been given here.
	sent := handoffOf(state, input, m.assignedAltitude(ctx, state, input))
	sent.Runway, sent.SameChannel, sent.EmergencyAirport = judged.Slot("runway"), sameChannel, airport
	rec.coordinate(coordinationHandoff, to.Role, to.ID, sent)
	// Still emergency assistance, which owes no readback, but "contact" carries
	// the element a cockpit tunes from, as every other handoff's does: an
	// aircraft the console flies tunes from it and from nothing else (#1436).
	// None on a shared channel, where there is nothing to tune.
	return rec.instruct(input, contract.CategoryEmergencyAssistance, words,
		contract.ContactElements(to.ID, to.FrequencyHz, input.Station.FrequencyHz))
}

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

// directToField is the clearance to the field and where it is from the
// aircraft: "cleared direct Pueblo airport, eleven o'clock, one four miles".
func (m *Module) directToField(ctx context.Context, input contract.Input, field contract.Airport) contract.Words {
	place := line("airport", "name", m.fieldWords(ctx, field.ICAO))
	direct := line("cleared_direct_airport", "airport", place)
	if canadian(input) {
		direct = line("proceed_direct", "fix", place)
	}
	ownshipPosition := input.World.Ownship.Position()
	if !ownshipPosition.Usable() {
		return direct
	}
	return joined(", ", direct, m.whereIs(input, field))
}

// whereIs is a field's clock position and distance from the aircraft.
func (*Module) whereIs(input contract.Input, field contract.Airport) contract.Words {
	where := see(input.World.Ownship, field.LatitudeDeg, field.LongitudeDeg)
	return line("airport_position", "clock", clockWords(where.clock), "distance", spokenDistance(where.distanceNM))
}

// diverting reports an aircraft in an emergency going to land at a field this
// position knows. Nothing is planned for its filed arrival any more.
func diverting(state State) bool { return state.Emergency != nil && state.Emergency.Airport != "" }

// landingFields finds fields for an aircraft in an emergency.
func (m *Module) landingFields() contract.LandingFields {
	return contract.LandingFields{Airports: m.airports, Nearby: m.nearby, Surfaces: m.surfaces,
		Fixes: m.fixes, Wake: m.wake, Sizes: m.sizes}
}

// saidAirport is the airport an aircraft in an emergency named by its
// identifier: in the airport slot, as the fix it asked to go direct to, or
// spelled out. Empty where it named none.
func (m *Module) saidAirport(ctx context.Context, state State, input contract.Input, judged judgement) string {
	said := contract.SaidField{Slots: []string{judged.Slot("airport"), judged.Slot("fix")},
		From: input.World.Ownship.Position()}
	if state.Emergency != nil {
		said.Held = state.Emergency.Airport
	}
	if input.Transcript != nil {
		said.Transcript = input.Transcript.Text
	}
	landingFields := m.landingFields()
	return landingFields.Identified(ctx, said)
}

// namedAirport is the airport a pilot asked to land at, and whether they named
// one at all.
//
// A pilot names an airport the way they say it, not as its identifier, and the
// judge writes it down as said; an identifier has been read already. A name is
// matched first against the two airports this flight has any business with,
// the one it left and the one it filed for, because a mayday out of a
// departure is most often a return, and then against the fields close by. A
// name that fits both ends of the flight, or nothing, is an airport named and
// not found: the pilot is asked for it.
//
// What it must never be is the destination for want of a better answer.
// Climbing out of Toronto for La Guardia, ACA252 declared a mayday and asked
// for vectors back to "Toronto International Airport"; the name was not an
// identifier, and the centre handed it to New York Approach.
func (m *Module) namedAirport(ctx context.Context, input contract.Input, said string) (string, bool) {
	if !contract.NamesAirport(said) && !strings.Contains(strings.ToLower(said), "departure") {
		return "", false
	}
	if m.airports == nil {
		return "", true
	}
	origins := m.origins(ctx, input)
	if strings.Contains(strings.ToLower(said), "departure") && len(origins) > 0 {
		return origins[0], true
	}
	candidates := origins
	if destination, _, filed := m.filed(ctx, input); filed {
		candidates = append(candidates, destination)
	}
	matched := ""
	for _, icao := range candidates {
		if icao == matched {
			continue
		}
		airport, found, err := m.airports.Airport(ctx, icao)
		if err != nil || !found || !contract.SharesAirportName(said, airport.Name+" "+airport.City) {
			continue
		}
		if matched != "" {
			return "", true
		}
		matched = icao
	}
	if matched == "" {
		landingFields := m.landingFields()
		matched = landingFields.Named(ctx, said, input.World.Ownship)
	}
	return matched, true
}

// origins are the airports this flight left from: the field its clearance was
// issued at, then the origin its plan was filed from.
func (m *Module) origins(ctx context.Context, input contract.Input) []string {
	var out []string
	add := func(icao string) {
		icao = strings.ToUpper(strings.TrimSpace(icao))
		if slices.Contains(out, icao) {
			return
		}
		if icao != "" {
			out = append(out, icao)
		}
	}
	if m.strips != nil {
		if strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && onTheBoard {
			add(strip.Facility)
		}
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			add(plan.Origin)
		}
	}
	return out
}
