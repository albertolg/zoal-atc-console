package delivery

import (
	"context"
	"maps"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// resolve turns an identifier into the field it names, wherever the identifier
// came from. A filed plan and a spoken request are the same question here.
//
// Only the identifier resolves it. Three airports are called Toronto, and a
// clearance limit is the one element of this transmission a pilot will fly
// towards, so an identifier that names exactly one field is what this
// controller will take.
func (m *Module) resolve(ctx context.Context, icao string) (contract.Airport, string, string) {
	icao = normalizeICAO(icao)
	if icao == "" {
		return contract.Airport{}, "", "not_given"
	}
	if m.airports == nil {
		return contract.Airport{}, icao, "no_airport_source"
	}
	airport, found, err := m.airports.Airport(ctx, icao)
	if err != nil {
		return contract.Airport{}, icao, "destination_lookup_failed"
	}
	if !found {
		return contract.Airport{}, icao, "unknown"
	}
	return airport, icao, ""
}

// normalizeICAO reduces a spelled or transcribed identifier to the form the
// dataset is keyed on. Anything that is not three or four letters and digits is
// not an identifier and is refused rather than guessed at.
func normalizeICAO(spoken string) string {
	var out strings.Builder
	for _, char := range strings.ToUpper(strings.TrimSpace(spoken)) {
		switch {
		case char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
			out.WriteRune(char)
		}
	}
	identifier := out.String()
	if len(identifier) < 3 || len(identifier) > 4 {
		return ""
	}
	return identifier
}

// planIsNotThisDeparture reports why a filed plan is not this flight's
// departure from this field, or nothing.
//
// Only the origin is checked, and only when the plan states one. A plan filed
// from somewhere else is either somebody else's or an earlier leg, and either
// way its route is not the route out of here. A plan that names no origin is
// not evidence of anything and is left alone: refusing those would refuse most
// of what a simulator files.
func planIsNotThisDeparture(filed contract.FlightPlan, facility string) string {
	origin := normalizeICAO(filed.Origin)
	here := normalizeICAO(facility)
	if origin == "" || here == "" || origin == here {
		return ""
	}
	return "filed_from_" + origin
}

// heldDestination keeps the destination this flight already has when the pilot
// named it and the model wrote down a different one.
//
// DAL114 held a clearance to Los Angeles Intl and asked for it again: "IFR to
// Los Angeles KALYM Alpha X-ray". The model filled the destination with KLAS,
// and since a different destination is not a repeat, Delivery read that as a
// request for a new limit and amended the clearance to Harry Reid Intl. Nobody
// asked for Las Vegas. The words named the airport on the strip, and an amended
// limit is a change somebody asked for (FAA JO 7110.65 4-2-5), not a change
// to whichever airport the model mapped a city to.
//
// So a destination the model gave is replaced by the one already held, from
// the clearance or else the filed plan, when the transcript names the held
// airport and does not name the model's. A pilot who says the name of a
// different airport still gets it, and so does one who names neither, because
// that is the model reading an identifier this check cannot read.
func (m *Module) heldDestination(ctx context.Context, state State, filed contract.FlightPlan, input contract.Input, judged judgement) judgement {
	asked := normalizeICAO(judged.Slot("destination_icao"))
	if asked == "" || input.Transcript == nil {
		return judged
	}
	held := ""
	switch {
	case state.Clearance != nil && state.Clearance.DestinationICAO != "":
		held = state.Clearance.DestinationICAO
	case filed.Destination != "" && planIsNotThisDeparture(filed, input.Station.Facility) == "":
		held = normalizeICAO(filed.Destination)
	}
	if held == "" || held == asked {
		return judged
	}
	airport, _, problem := m.resolve(ctx, held)
	if problem != "" {
		return judged
	}
	said := input.Transcript.Text
	if !namesAirport(said, airport) {
		return judged
	}
	if other, _, problem := m.resolve(ctx, asked); problem == "" && namesAirport(said, other) {
		return judged
	}
	slots := make(contract.Slots, len(judged.Slots))
	maps.Copy(slots, judged.Slots)
	slots["destination_icao"] = held
	judged.Slots = slots
	return judged
}

// genericAirportWords are what every airport is called, and so name none of
// them. "Los Angeles Intl" is named by "Los Angeles".
var genericAirportWords = map[string]bool{
	"intl": true, "international": true, "airport": true, "arpt": true, "apt": true,
	"regional": true, "rgnl": true, "municipal": true, "muni": true,
	"field": true, "airfield": true, "aerodrome": true,
}

// namesAirport is whether a transmission says an airport's name or its city,
// which is how most pilots say where they are going. A published name can have
// several parts — "Montreal / Pierre Elliott Trudeau Intl" — and saying any one
// of them whole names the airport.
func namesAirport(said string, airport contract.Airport) bool {
	text := " " + strings.Join(airportWords(said), " ") + " "
	parts := strings.FieldsFunc(airport.Name, func(r rune) bool { return r == '/' || r == ',' })
	for _, part := range append(parts, airport.City) {
		var kept []string
		for _, word := range airportWords(part) {
			if !genericAirportWords[word] {
				kept = append(kept, word)
			}
		}
		if len(kept) > 0 && strings.Contains(text, " "+strings.Join(kept, " ")+" ") {
			return true
		}
	}
	return false
}

func airportWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}
