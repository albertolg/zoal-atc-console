package transcription

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// routeFixLimit bounds how many navlog points go into a prompt. The filed
// route string names the procedures and the airways' ends, which is what a
// pilot says most; the navlog's own points are for "request direct", and a
// long-haul plan has a hundred of them.
const routeFixLimit = 12

// Plans reads the plan a flight filed.
type Plans interface {
	Get(ctx context.Context, flightID string) (flightplan.Plan, bool, error)
}

// SituationsConfig is what the transcriber may be told beside who is
// flying. Every field is optional: a console hosting no navdata still knows
// the callsign, and one that knows nothing at all transcribes with the
// generic prompt.
type SituationsConfig struct {
	Plans     Plans
	Dataset   *navdata.Dataset
	Directory *routing.Directory
	// Handoffs is who has been working the flight, so the station named in
	// the prompt is the one routing will hand the turn to.
	Handoffs  routing.Handoffs
	Telephony contract.Telephony
}

// Situations is what the transcriber is told about a flight (SituationSource).
type Situations struct {
	flights   Flights
	plans     Plans
	dataset   *navdata.Dataset
	directory *routing.Directory
	handoffs  routing.Handoffs
	telephony contract.Telephony
}

var _ SituationSource = (*Situations)(nil)

func NewSituations(flights Flights, cfg SituationsConfig) *Situations {
	return &Situations{
		flights: flights, plans: cfg.Plans, dataset: cfg.Dataset, directory: cfg.Directory,
		handoffs: cfg.Handoffs, telephony: cfg.Telephony,
	}
}

func (s *Situations) Situation(ctx context.Context, flightID string, channel contract.FrequencyHz) (Situation, error) {
	var situation Situation
	record, _, err := s.flights.Get(ctx, flightID)
	if err != nil {
		return Situation{}, err
	}
	situation.Callsign = strings.ToUpper(strings.TrimSpace(record.Callsign))
	if s.telephony != nil && len(situation.Callsign) > 3 {
		situation.Telephony, _ = s.telephony.Telephony(situation.Callsign[:3])
	}

	var plan flightplan.Plan
	if s.plans != nil {
		if plan, _, err = s.plans.Get(ctx, flightID); err != nil {
			return Situation{}, err
		}
	}

	// Who the pilot keyed up to, by the channel captured when they did — the
	// same question routing will ask of the same fact, so the name in the
	// prompt is the station the transcript will reach. It used to be asked
	// here without the handoff, and after one into Incheon it would have
	// primed whisper with Gimpo while the turn went to Incheon.
	facility := record.AirportID
	if s.directory != nil && channel != 0 {
		station, found, err := s.directory.Calling(ctx, s.handoffs, flightID, record.AirportID, channel, record.Ownship)
		if err != nil {
			return Situation{}, err
		}
		if found {
			situation.Station = spokenStation(station)
			if station.Facility != "" {
				facility = station.Facility
			}
		}
	}
	if s.directory != nil && facility != "" {
		stations, err := s.directory.At(ctx, facility)
		if err != nil {
			return Situation{}, err
		}
		for _, station := range stations {
			situation.Stations = append(situation.Stations, spokenStation(station))
			situation.Frequencies = append(situation.Frequencies, spokenMHz(station.FrequencyHz))
		}
	}

	// The field being worked, then where the flight is going and where it came
	// from: the places a pilot names, and the runways they are given.
	airports := map[string]*navdata.Airport{}
	for _, icao := range []string{facility, plan.Destination, plan.Origin} {
		icao = strings.ToUpper(strings.TrimSpace(icao))
		if icao == "" || airports[icao] != nil || s.dataset == nil {
			continue
		}
		airport, found, err := s.dataset.Airport(ctx, icao)
		if err != nil {
			return Situation{}, err
		}
		if !found {
			continue
		}
		airports[icao] = airport
		situation.Places = append(situation.Places, airport.City, airport.Name)
		if icao == strings.ToUpper(plan.Origin) && icao != strings.ToUpper(facility) {
			// Somewhere the aircraft has left: its runways are behind it.
			continue
		}
		for _, runway := range airport.Surface.Runways {
			for _, end := range runway.Ends {
				situation.Runways = append(situation.Runways, end.Ident)
			}
		}
	}

	situation.Route = filedRoute(plan, airports)
	return situation, nil
}

// filedRoute is the route as filed, with each procedure said as what it is —
// "DEDKI5 departure", "HABBS7 arrival" — when the field it belongs to
// publishes it, and then the navlog's points.
func filedRoute(plan flightplan.Plan, airports map[string]*navdata.Airport) []string {
	kinds := map[string]contract.ProcedureKind{}
	for _, icao := range []string{plan.Origin, plan.Destination} {
		airport := airports[strings.ToUpper(strings.TrimSpace(icao))]
		if airport == nil {
			continue
		}
		for _, procedure := range airport.Procedures {
			if procedure.Kind == contract.ProcedureSID || procedure.Kind == contract.ProcedureSTAR {
				kinds[strings.ToUpper(procedure.Ident)] = procedure.Kind
			}
		}
	}
	var route []string
	for token := range strings.FieldsSeq(plan.Route) {
		ident, _, _ := strings.Cut(strings.ToUpper(token), "/")
		if ident == "" || ident == "DCT" {
			continue
		}
		switch kinds[ident] {
		case contract.ProcedureSID:
			ident += " departure"
		case contract.ProcedureSTAR:
			ident += " arrival"
		}
		route = append(route, ident)
	}
	added := 0
	for _, fix := range plan.Fixes {
		ident := strings.ToUpper(strings.TrimSpace(fix.Ident))
		if ident == "" || strings.EqualFold(ident, plan.Origin) || strings.EqualFold(ident, plan.Destination) {
			continue
		}
		if added == routeFixLimit {
			break
		}
		route = append(route, ident)
		added++
	}
	return route
}

// spokenMHz is a channel as whisper writes one it hears: "121.9", "118.35",
// "128.175".
func spokenMHz(hz contract.FrequencyHz) string {
	if hz == 0 {
		return ""
	}
	return strconv.FormatFloat(frequency.MHz(hz), 'f', -1, 64)
}

// spokenStation is a position the way a pilot says it, for the prompt.
//
// apt.dat names a field's frequencies in a radio operator's shorthand — KMIA's
// delivery is "CLNC DEL", its tower "TWR" — and that shorthand went into
// whisper's prompt verbatim. Whisper writes what its prompt primes it to:
// "cleared to land" on Miami Tower came back "CLNC, runway 09, Air Canada 21",
// Tower could not read it as a readback, and said the landing clearance four
// times. A name in shorthand is replaced by the position as it is spoken; one
// that is already words — "Ground South", "Arrival Low Inner" — is kept,
// because that is what the pilot says.
func spokenStation(station contract.StationView) string {
	name := strings.TrimSpace(station.Name)
	if name != "" && !shorthand(name) {
		return name
	}
	switch station.Role {
	case contract.RoleDelivery:
		return "Clearance Delivery"
	case contract.RoleGround:
		return "Ground"
	case contract.RoleTower:
		return "Tower"
	case contract.RoleDeparture:
		return "Departure"
	case contract.RoleApproach:
		return "Approach"
	case contract.RoleCenter:
		return "Center"
	case contract.RoleOceanic:
		return "Oceanic"
	}
	return ""
}

// shorthand is a name made only of a radio operator's abbreviations.
func shorthand(name string) bool {
	for _, word := range strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool {
		return r == ' ' || r == '-' || r == '/'
	}) {
		if !abbreviations[word] {
			return false
		}
	}
	return true
}

// abbreviations are the shorthand apt.dat writes position names in.
var abbreviations = map[string]bool{
	"CLNC": true, "CLR": true, "DEL": true, "GND": true, "TWR": true, "APP": true,
	"DEP": true, "CTR": true, "ATIS": true, "UNICOM": true, "CTAF": true, "ARR": true,
	"RDO": true, "FSS": true, "APCH": true, "TRML": true, "RMP": true, "RAMP": true,
}
