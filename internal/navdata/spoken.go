package navdata

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The name a position is called by on the radio: "Ottawa Clearance", "Kennedy
// Ground", "NorCal Approach", "Toronto Ground South".
//
// apt.dat's frequency labels are not that. They are whatever a scenery author
// typed, and they follow no convention: Ottawa's are DLV, GND, TWR and ARR,
// Kennedy's CLNC DEL and KENNEDY TWR, Heathrow's "Heathrow Ground 1". A pilot
// pressing the button to call Ottawa's delivery said "DLV, Air Canada forty
// ninety-six", because the label was spoken as it was written. Across the
// 16,197 controller rows in the installation's apt.dat the labels use DLV,
// CLD, CLR, CLNC, RDR, CNTR and more, so a table of abbreviations to expand
// was always one short.
//
// So the name is built from what each source knows rather than read from the
// label, the way X-Plane's own ATC says it:
//
//   - the place: the call name Navigraph (Jeppesen) publishes for the channel,
//     which is the name the unit answers to and not always the city's: KJFK's
//     tower is KENNEDY, KSFO's approach NORCAL. Then the call name it publishes
//     for the same service at the field, a place the label writes, the field's
//     city, and its name.
//   - the service: what the frequency was classified as, in the words of the
//     field's own standard. Clearance delivery is "Clearance" under the FAA and
//     in Canada, and "Delivery" under ICAO and CAP 413 (Annex 10 Vol II
//     5.2.1.7.2.1). A label that names a variant of the service keeps it:
//     Arrival, Terminal, Director, Radar.
//   - the qualifier: what the label adds after the service, "South", "2",
//     "VFR North", because no other source says which of a field's positions
//     this one is.

// spokenService is how a word in a label is said as the service it names.
// Delivery has no entry: its word is the standard's.
var spokenService = map[string]string{
	"GND": "Ground", "GRD": "Ground", "GROUND": "Ground",
	"TWR": "Tower", "TOWER": "Tower",
	"APP": "Approach", "APR": "Approach", "APPR": "Approach", "APPROACH": "Approach",
	"GCA": "Approach", "PAR": "Approach",
	"ARR": "Arrival", "ARRIVAL": "Arrival", "ARRIVALS": "Arrival",
	"TML": "Terminal", "TERMINAL": "Terminal",
	"DIRECTOR": "Director",
	"RADAR":    "Radar", "RDR": "Radar",
	"DEP": "Departure", "DEPARTURE": "Departure", "DEPARTURES": "Departure",
	"CTR": "Center", "CNTR": "Center", "CENTER": "Center", "CENTRE": "Centre", "ACC": "Center",
	"CONTROL": "Control",
}

// deliveryWords are the ways a label says clearance delivery.
var deliveryWords = map[string]bool{
	"DEL": true, "DELIVERY": true, "DLV": true, "CLNC": true, "CLEARANCE": true,
	"CLR": true, "CD": true, "CLD": true, "PDC": true,
}

// spokenWords are the other abbreviations a label uses, said in full.
var spokenWords = map[string]string{
	"APRT": "Airport", "INTL": "International", "RGNL": "Regional", "MUNI": "Municipal",
}

// qualifierWords say which of a field's positions this is wherever they stand
// in the label: "NORTH TWR" and "TWR NORTH" are the same tower.
var qualifierWords = map[string]bool{
	"NORTH": true, "SOUTH": true, "EAST": true, "WEST": true,
	"INNER": true, "OUTER": true, "HIGH": true, "LOW": true, "UPPER": true, "LOWER": true,
	"FINAL": true, "VFR": true, "IFR": true, "HELI": true,
}

// centreWords after a service word say which of the field's positions it is.
var centreWords = map[string]bool{"CENTER": true, "CENTRE": true, "CTR": true, "CNTR": true}

// acronyms are qualifiers said letter by letter, and written that way.
var acronyms = map[string]bool{"VFR": true, "IFR": true}

// ignoredWords say something about the channel and nothing about who answers
// on it.
var ignoredWords = map[string]bool{
	"STBY": true, "STANDBY": true, "ALT": true, "ALTN": true, "PRI": true, "SEC": true,
}

// CallNames are the call names Navigraph publishes, per airport: by channel,
// and by service for a channel it does not list.
type CallNames map[string]airportCalls

type airportCalls struct {
	byHz      map[contract.FrequencyHz]string
	byService map[Service]string
}

// ReadCallNames reads every controller call name from Navigraph's airport
// communications table.
func ReadCallNames(ctx context.Context, path string) (CallNames, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, fmt.Errorf("navdata: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(a.ident, ''), COALESCE(c.type, ''), COALESCE(c.frequency, 0), COALESCE(c.name, '')
		FROM com c JOIN airport a ON a.airport_id = c.airport_id
		ORDER BY a.ident, c.com_id`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	calls := CallNames{}
	for rows.Next() {
		var ident, kind, name string
		var khz int64
		if err := rows.Scan(&ident, &kind, &khz, &name); err != nil {
			return nil, fmt.Errorf("navdata: read %s: %w", path, err)
		}
		service, controlled := navigraphServices[strings.ToUpper(strings.TrimSpace(kind))]
		name = strings.TrimSpace(name)
		hz := navigraphHz(khz)
		if !controlled || name == "" || hz == 0 {
			continue
		}
		ident = strings.ToUpper(strings.TrimSpace(ident))
		airport, found := calls[ident]
		if !found {
			airport = airportCalls{byHz: map[contract.FrequencyHz]string{}, byService: map[Service]string{}}
			calls[ident] = airport
		}
		if _, named := airport.byHz[hz]; !named {
			airport.byHz[hz] = name
		}
		if _, named := airport.byService[service]; !named {
			airport.byService[service] = name
		}
	}
	return calls, rows.Err()
}

// NameFrequencies gives every controller frequency of every airport its spoken
// name. Calls may be nil, where the installation has no Navigraph export.
func NameFrequencies(airports map[string]*Airport, calls CallNames) {
	for _, airport := range airports {
		for i := range airport.Frequencies {
			airport.Frequencies[i].Spoken = spokenName(airport, airport.Frequencies[i], calls[airport.ICAO])
		}
	}
}

// spokenName is one frequency's name on the radio, or nothing for a channel no
// controller answers.
func spokenName(airport *Airport, frequency Frequency, calls airportCalls) string {
	if !frequency.Service.Controlled() {
		return ""
	}
	labelPlace, serviceWord, qualifiers := readLabel(frequency.Name, airport)

	place := calls.byHz[frequency.Hz]
	if place == "" {
		place = calls.byService[frequency.Service]
	}
	if place == "" {
		place = labelPlace
	}
	if place == "" {
		place = strings.TrimSpace(airport.City)
	}
	if place == "" {
		place = strings.TrimSpace(airport.Name)
	}

	service := serviceWord
	if frequency.Service == ServiceDelivery || service == "" {
		service = serviceName(frequency.Service, airport.Country)
	}
	var words []string
	if place != "" {
		words = append(words, spokenCase(place))
	}
	words = append(words, service)
	words = append(words, qualifiers...)
	return strings.Join(words, " ")
}

// readLabel splits a label into the place it writes, the service word it uses
// for the frequency's service, and what it qualifies the position with.
//
// Words before the first service word are the place, and words after it the
// qualifier, which is how labels are written: "KENNEDY TWR", "Heathrow Ground
// 1", "TWR VFR NORTH". A second service word is a combined position ("GND
// CLR") and is dropped, because the frequency is the first one's. The field's
// own identifier is never a place.
func readLabel(label string, airport *Airport) (place, service string, qualifiers []string) {
	fields := strings.FieldsFunc(label, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("/,()[]-.", r)
	})
	var placeWords []string
	seenService := false
	upper := make([]string, len(fields))
	for i, field := range fields {
		upper[i] = strings.ToUpper(field)
	}
	for i, field := range fields {
		word := upper[i]
		switch {
		case word == strings.ToUpper(airport.ICAO) || (airport.IATA != "" && word == strings.ToUpper(airport.IATA)):
			continue
		case ignoredWords[word]:
			continue
		case seenService && centreWords[word]:
			// "Ground Center" is Toronto's centre ground position, not a
			// ground position combined with a centre. Spelled out, and
			// dropped where it says the service again: "Melbourne Center
			// CNTR" is Melbourne Center.
			if spelled := spokenService[word]; !strings.EqualFold(spelled, service) {
				qualifiers = append(qualifiers, spelled)
			}
			continue
		case partOfAName(upper, i):
			// "DEL RIO APP": Del Rio's, not a delivery.
		case deliveryWords[word] || spokenService[word] != "" || frequencyWords[word] != "":
			if !seenService {
				service = spokenService[word]
				seenService = true
			}
			continue
		case acronyms[word]:
			qualifiers = append(qualifiers, word)
			continue
		case qualifierWords[word] || strings.Trim(word, "0123456789") == "":
			qualifiers = append(qualifiers, spokenCase(field))
			continue
		}
		if expanded, ok := spokenWords[word]; ok {
			field = expanded
		}
		if seenService {
			qualifiers = append(qualifiers, spokenCase(field))
		} else {
			placeWords = append(placeWords, field)
		}
	}
	return strings.Join(placeWords, " "), service, qualifiers
}

// serviceName is the service said in the words of the field's standard.
func serviceName(service Service, country string) string {
	switch service {
	case ServiceDelivery:
		switch contract.StandardOf(country) {
		case contract.StandardICAO, contract.StandardUK:
			return "Delivery"
		default:
			// The FAA's and NAV CANADA's position is Clearance Delivery, and a
			// pilot calls it "Clearance". A field naming no country keeps the
			// word it was always flown with.
			return "Clearance"
		}
	case ServiceGround:
		return "Ground"
	case ServiceTower:
		return "Tower"
	case ServiceApproach:
		return "Approach"
	case ServiceDeparture:
		return "Departure"
	case ServiceCenter:
		if contract.StandardOf(country) == contract.StandardFAA {
			return "Center"
		}
		return "Centre"
	default:
		return ""
	}
}

// spokenCase is a word as a name is written: the source's own case where it
// has one, and an all-capitals source's in title case. "NEW YORK" is "New
// York"; "NorCal" stays as Navigraph or the label wrote it.
func spokenCase(text string) string {
	if strings.ToUpper(text) != text {
		return text
	}
	words := strings.Fields(strings.ToLower(text))
	for i, word := range words {
		runes := []rune(word)
		runes[0] = unicode.ToUpper(runes[0])
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}
