package delivery

import (
	"context"
	"maps"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// resolve turns an identifier into the field it names, whether it was filed or
// spoken.
//
// Only an identifier is accepted, because airport names are ambiguous and the
// pilot will fly to the clearance limit. The second return is the normalized
// identifier, and the third is why no field was found.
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
// A plan filed from another field is somebody else's or an earlier leg, so its
// route does not start here. Many simulator plans state no origin, and those
// are accepted.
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
// A different destination would otherwise be taken as a request to amend the
// clearance limit (FAA JO 7110.65 4-2-5). The model's answer is replaced by the
// destination held, from the clearance or else the filed plan, only when the
// transcript names the held airport and not the model's. If the transcript
// names neither, the model may have read a spoken identifier, so its answer
// stands.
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

// genericAirportWords are words common to many airport names, so they identify
// none of them.
var genericAirportWords = map[string]bool{
	"intl": true, "international": true, "airport": true, "arpt": true, "apt": true,
	"regional": true, "rgnl": true, "municipal": true, "muni": true,
	"field": true, "airfield": true, "aerodrome": true,
}

// namesAirport is whether a transmission says an airport's name or its city. A
// published name can have several parts, as in "Montreal / Pierre Elliott
// Trudeau Intl", and saying any whole part counts.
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
