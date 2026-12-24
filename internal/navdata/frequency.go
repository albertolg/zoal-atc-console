package navdata

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Service is what a published frequency actually is.
//
// The apt.dat row code does not answer this. X-Plane types tower, arrival and
// departure alike as 1054, and a large share of 1054 rows are advisory services
// with no controller at all. v1 learned that in flight: a pilot was sent to
// "Winnipeg Tower 119.500" when Winnipeg Tower is 118.300 and 119.500 is
// Arrival, because the row code decided and the name was ignored. Sending a
// pilot to the wrong controller is an error they cannot recover from without
// guessing, so here the name decides and the code is only the fallback.
type Service string

const (
	ServiceDelivery  Service = "delivery"
	ServiceGround    Service = "ground"
	ServiceTower     Service = "tower"
	ServiceApproach  Service = "approach"
	ServiceDeparture Service = "departure"
	ServiceCenter    Service = "center"
	ServiceATIS      Service = "atis"
	// ServiceAdvisory is a published channel with nobody controlling on it:
	// UNICOM, CTAF, a mandatory frequency, a flight service station. A field
	// the console believes has a tower is a field it will tell pilots to call.
	ServiceAdvisory Service = "advisory"
	ServiceOther    Service = "other"
)

// Role maps a service to the controller that would work it, if any.
func (s Service) Role() (contract.Role, bool) {
	switch s {
	case ServiceDelivery:
		return contract.RoleDelivery, true
	case ServiceGround:
		return contract.RoleGround, true
	case ServiceTower:
		return contract.RoleTower, true
	case ServiceApproach:
		return contract.RoleApproach, true
	case ServiceDeparture:
		return contract.RoleDeparture, true
	case ServiceCenter:
		return contract.RoleCenter, true
	default:
		return "", false
	}
}

// Controlled reports whether a human controller could staff this channel.
func (s Service) Controlled() bool {
	_, ok := s.Role()
	return ok
}

// Frequency is one published channel at an airport.
type Frequency struct {
	Service Service `json:"service"`
	// Name is the label the source publishes, exactly as written: "DLV",
	// "KENNEDY TWR", "Ground South". It is read for what the frequency is,
	// and never said.
	Name string `json:"name,omitempty"`
	// Spoken is what the position is called on the radio, built in
	// spoken.go: "Ottawa Clearance". Empty for a channel no controller
	// answers.
	Spoken string               `json:"spoken,omitempty"`
	Hz     contract.FrequencyHz `json:"hz"`
	// Code is the apt.dat row it came from, kept so a surprising
	// classification can be traced back to the source row.
	Code string `json:"code"`
}

// named maps a token in a frequency's name to what it means. Order does not
// matter here; specificity is handled by scoring longer, less ambiguous tokens
// ahead of the vague ones.
var frequencyWords = map[string]Service{
	"DEL": ServiceDelivery, "DELIVERY": ServiceDelivery, "DLV": ServiceDelivery,
	"CLNC": ServiceDelivery, "CLEARANCE": ServiceDelivery, "CLR": ServiceDelivery,
	"CD": ServiceDelivery, "CLD": ServiceDelivery, "PDC": ServiceDelivery,

	"GND": ServiceGround, "GROUND": ServiceGround, "GRD": ServiceGround,

	"TWR": ServiceTower, "TOWER": ServiceTower,

	"APP": ServiceApproach, "APPROACH": ServiceApproach, "APR": ServiceApproach,
	"ARR": ServiceApproach, "ARRIVAL": ServiceApproach, "ARRIVALS": ServiceApproach,
	"TERMINAL": ServiceApproach, "TML": ServiceApproach, "DIRECTOR": ServiceApproach,
	"RADAR": ServiceApproach, "PAR": ServiceApproach, "GCA": ServiceApproach,
	// Hong Kong publishes its terminal radar as "HONG KONG RDR".
	"RDR": ServiceApproach,

	"DEP": ServiceDeparture, "DEPARTURE": ServiceDeparture, "DEPARTURES": ServiceDeparture,

	"CTR": ServiceCenter, "CENTER": ServiceCenter, "CENTRE": ServiceCenter,
	"ACC": ServiceCenter, "OCEANIC": ServiceCenter,
	// "FORT WORTH CNTR", "ANCHORAGE CNTR": a centre a field lists, under the
	// approach row code, which took it for an approach position.
	"CNTR": ServiceCenter,

	"ATIS": ServiceATIS, "AWOS": ServiceATIS, "ASOS": ServiceATIS,
	"AWIB": ServiceATIS, "AWIS": ServiceATIS, "VOLMET": ServiceATIS,
	"DATIS": ServiceATIS,

	"UNICOM": ServiceAdvisory, "CTAF": ServiceAdvisory, "RADIO": ServiceAdvisory,
	"RDO": ServiceAdvisory, "INFO": ServiceAdvisory, "INFORMATION": ServiceAdvisory,
	"AFIS": ServiceAdvisory, "FIS": ServiceAdvisory, "MF": ServiceAdvisory,
	"ATF": ServiceAdvisory, "TRAFFIC": ServiceAdvisory, "FSS": ServiceAdvisory,
	"AAS": ServiceAdvisory, "AGN": ServiceAdvisory,
	// CYUL publishes 134.15 as "MONTREAL VFR ADVSY" under the approach row
	// code. It is an advisory service for VFR traffic, and a centre that took
	// it for the approach position handed an IFR arrival to it.
	"ADVSY": ServiceAdvisory, "ADVISORY": ServiceAdvisory,
	"APRON": ServiceOther, "RAMP": ServiceOther, "OPS": ServiceOther,
	"COMPANY": ServiceOther, "EMERGENCY": ServiceOther, "FIRE": ServiceOther,
}

// nameWords splits a published name into the words that might identify it.
//
// A slash separates words rather than joining them: "GND/CLEARANCE DELIVERY" is
// a combined position and the first service named is the one being described,
// so it has to break into GND, CLEARANCE and DELIVERY rather than staying one
// unrecognisable token and falling through to whatever the row code guessed.
func nameWords(name string) []string {
	fields := strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '/' || r == ',' || r == '(' || r == ')' ||
			r == '[' || r == ']' || r == '-' || r == '.'
	})
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

// ambiguousWords are service abbreviations that are also words in place
// names: DEL is delivery, and the "del" of Del Rio and Mar del Plata.
var ambiguousWords = map[string]bool{"DEL": true}

// partOfAName reports whether the word at i is a place name's rather than a
// service's: an ambiguous word with a plain service word after it. "DEL RIO
// APP" is Del Rio's approach, and was classified as a delivery position.
func partOfAName(words []string, i int) bool {
	if !ambiguousWords[words[i]] {
		return false
	}
	for _, later := range words[i+1:] {
		if _, service := frequencyWords[later]; service && !ambiguousWords[later] {
			return true
		}
	}
	return false
}

// codeService is what the row code claims, used only when the name says nothing.
var codeService = map[string]Service{
	"1050": ServiceATIS, "1051": ServiceAdvisory, "1052": ServiceDelivery,
	"1053": ServiceGround, "1054": ServiceTower, "1055": ServiceApproach,
	"1056": ServiceDeparture,
}

// classify decides what a published frequency is.
//
// The name wins wherever it says anything at all, because the name is what the
// chart says and the code is what the file format could express. When several
// words in a name claim different things the first one wins, which matches how
// these are written: "TWR VFR NORTH" is a tower, and the rest qualifies it.
func classify(code, name string) Service {
	words := nameWords(name)
	for i, word := range words {
		if service, found := frequencyWords[word]; found && !partOfAName(words, i) {
			return service
		}
	}
	if service, found := codeService[code]; found {
		return service
	}
	return ServiceOther
}
