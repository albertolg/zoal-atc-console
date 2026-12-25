package navdata

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Service is what a published frequency is for.
//
// The apt.dat row code does not answer this. X-Plane types tower, arrival and
// departure alike as 1054, and a large share of 1054 rows are advisory services
// with no controller at all. The name therefore decides and the code is only
// the fallback, because a pilot sent to the wrong controller cannot recover
// without guessing.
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
	// UNICOM, CTAF, a mandatory frequency, a flight service station. Mistaking
	// one for a tower would send pilots to call nobody.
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

// frequencyWords maps a word in a frequency's name to the service it means.
// Where a name has several, classify takes the first.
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
	// As in "HONG KONG RDR", a terminal radar.
	"RDR": ServiceApproach,

	"DEP": ServiceDeparture, "DEPARTURE": ServiceDeparture, "DEPARTURES": ServiceDeparture,

	"CTR": ServiceCenter, "CENTER": ServiceCenter, "CENTRE": ServiceCenter,
	"ACC": ServiceCenter, "OCEANIC": ServiceCenter,
	// As in "FORT WORTH CNTR": a centre a field lists under the approach row
	// code.
	"CNTR": ServiceCenter,

	"ATIS": ServiceATIS, "AWOS": ServiceATIS, "ASOS": ServiceATIS,
	"AWIB": ServiceATIS, "AWIS": ServiceATIS, "VOLMET": ServiceATIS,
	"DATIS": ServiceATIS,

	"UNICOM": ServiceAdvisory, "CTAF": ServiceAdvisory, "RADIO": ServiceAdvisory,
	"RDO": ServiceAdvisory, "INFO": ServiceAdvisory, "INFORMATION": ServiceAdvisory,
	"AFIS": ServiceAdvisory, "FIS": ServiceAdvisory, "MF": ServiceAdvisory,
	"ATF": ServiceAdvisory, "TRAFFIC": ServiceAdvisory, "FSS": ServiceAdvisory,
	"AAS": ServiceAdvisory, "AGN": ServiceAdvisory,
	// As in "MONTREAL VFR ADVSY", published under the approach row code. It is
	// an advisory service for VFR traffic, not somewhere to hand an IFR
	// arrival.
	"ADVSY": ServiceAdvisory, "ADVISORY": ServiceAdvisory,
	"APRON": ServiceOther, "RAMP": ServiceOther, "OPS": ServiceOther,
	"COMPANY": ServiceOther, "EMERGENCY": ServiceOther, "FIRE": ServiceOther,
}

// nameWords splits a published name into the words that might identify it. A
// slash separates words: "GND/CLEARANCE DELIVERY" is a combined position, and
// has to break into GND, CLEARANCE and DELIVERY to be recognised.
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
// service's: an ambiguous word with a plain service word after it, as in "DEL
// RIO APP".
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
// The name wins wherever it says anything, because it is what the chart says.
// When several words in a name claim different things the first one wins, which
// matches how names are written: "TWR VFR NORTH" is a tower, and the rest
// qualifies it. "Arrival ATIS" is the exception: there the first word says whose
// broadcast it is. Los Angeles and Atlanta publish theirs that way, and pilots
// were sent to Approach on it.
func classify(code, name string) Service {
	words := nameWords(name)
	for i, word := range words {
		if service, found := frequencyWords[word]; found && !partOfAName(words, i) {
			if traffic := service == ServiceApproach || service == ServiceDeparture; traffic &&
				i+1 < len(words) && frequencyWords[words[i+1]] == ServiceATIS {
				return ServiceATIS
			}
			return service
		}
	}
	if service, found := codeService[code]; found {
		return service
	}
	return ServiceOther
}
