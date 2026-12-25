package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The labels and Navigraph call names are the installation's own.
func TestAPositionIsCalledByItsPlaceServiceAndQualifier(t *testing.T) {
	ottawa := &Airport{ICAO: "CYOW", Name: "Ottawa MacDonald-Cartier Intl", City: "Ottawa", Country: "CAN Canada"}
	toronto := &Airport{ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl", City: "Toronto", Country: "CAN Canada"}
	kennedy := &Airport{ICAO: "KJFK", Name: "John F Kennedy Intl", City: "New York", Country: "USA United States"}
	sanFrancisco := &Airport{ICAO: "KSFO", Name: "San Francisco Intl", City: "San Francisco", Country: "USA United States"}
	heathrow := &Airport{ICAO: "EGLL", Name: "London Heathrow", City: "London", Country: "GBR United Kingdom"}
	incheon := &Airport{ICAO: "RKSI", Name: "Incheon Intl", City: "Seoul", Country: "KOR Korea"}
	nowhere := &Airport{ICAO: "XXXX", Name: "Somewhere Field"}

	navigraph := CallNames{
		"CYOW": {byHz: map[contract.FrequencyHz]string{119400000: "OTTAWA", 121900000: "OTTAWA"},
			byService: map[Service]string{ServiceDelivery: "OTTAWA", ServiceApproach: "OTTAWA"}},
		"KJFK": {byHz: map[contract.FrequencyHz]string{121900000: "KENNEDY", 128125000: "NEW YORK"},
			byService: map[Service]string{ServiceDelivery: "KENNEDY"}},
		"KSFO": {byHz: map[contract.FrequencyHz]string{134500000: "NORCAL"},
			byService: map[Service]string{ServiceGround: "SAN FRANCISCO"}},
	}
	cases := []struct {
		airport *Airport
		code    string
		label   string
		hz      contract.FrequencyHz
		want    string
	}{
		// Navigraph's call name for the channel, the service in Canada's word.
		{ottawa, "1052", "DLV", 119400000, "Ottawa Clearance"},
		{ottawa, "1053", "GND", 121900000, "Ottawa Ground"},
		// No call name for the channel: the one for the service at the field.
		{ottawa, "1055", "ARR", 135150000, "Ottawa Arrival"},
		// A qualifier after the service, and a place nobody else gave.
		{ottawa, "1054", "TWR VFR NORTH", 120100000, "Ottawa Tower VFR North"},
		// No Navigraph at all: the city, and the label's qualifier.
		{toronto, "1053", "Ground South", 121900000, "Toronto Ground South"},
		{toronto, "1052", "Clearance Delivery", 121300000, "Toronto Clearance"},
		{toronto, "1056", "Departures", 128800000, "Toronto Departure"},
		// The unit's call name, which is not the city's.
		{kennedy, "1053", "KENNEDY GND", 121900000, "Kennedy Ground"},
		{kennedy, "1052", "CLNC DEL", 135050000, "Kennedy Clearance"},
		{kennedy, "1055", "NEW YORK APP", 128125000, "New York Approach"},
		{sanFrancisco, "1055", "NORCAL APP", 134500000, "Norcal Approach"},
		{sanFrancisco, "1053", "GND", 121800000, "San Francisco Ground"},
		// ICAO and CAP 413 call it Delivery; a number qualifies a position.
		{heathrow, "1052", "Heathrow Delivery", 121980000, "Heathrow Delivery"},
		{heathrow, "1053", "Heathrow Ground 1", 121905000, "Heathrow Ground 1"},
		{heathrow, "1055", "Heathrow Director 2", 134980000, "Heathrow Director 2"},
		// CLD, CLR, RDR and CNTR are services, not places.
		{incheon, "1052", "INCHEON CLD", 121400000, "Incheon Delivery"},
		{incheon, "1052", "CLR DEL", 121450000, "Seoul Delivery"},
		{incheon, "1055", "INCHEON RDR", 119100000, "Incheon Radar"},
		{kennedy, "1055", "FORT WORTH CNTR", 133000000, "Fort Worth Center"},
		// Centre after a service word is which ground position it is.
		{toronto, "1053", "Ground Center", 119100000, "Toronto Ground Center"},
		// DEL is also "of": Del Rio's approach is not a delivery.
		{kennedy, "1055", "DEL RIO APP", 125000000, "Del Rio Approach"},
		{kennedy, "1055", "MAR DEL PLATA APP", 119900000, "Mar Del Plata Approach"},
		// A field naming no country says Clearance, and its own identifier is
		// not a place.
		{nowhere, "1052", "XXXX CLD", 121000000, "Somewhere Field Clearance"},
	}
	for _, c := range cases {
		frequency := Frequency{Service: classify(c.code, c.label), Name: c.label, Hz: c.hz, Code: c.code}
		assert.Equal(t, c.want, spokenName(c.airport, frequency, navigraph[c.airport.ICAO]),
			"%s %q", c.airport.ICAO, c.label)
	}
}

// A channel nobody controls is not given a name to call.
func TestAnAdvisoryChannelHasNoSpokenName(t *testing.T) {
	ottawa := &Airport{ICAO: "CYOW", City: "Ottawa", Country: "CAN Canada"}
	for _, label := range []string{"Quebec Radio", "APRT RDO", "UNICOM", "ATIS"} {
		frequency := Frequency{Service: classify("1052", label), Name: label, Hz: 123150000, Code: "1052"}
		assert.Empty(t, spokenName(ottawa, frequency, airportCalls{}), label)
	}
}

// CNTR and RDR are read as services, so the row code does not decide them.
func TestCNTRAndRDRAreClassified(t *testing.T) {
	assert.Equal(t, ServiceCenter, classify("1055", "FORT WORTH CNTR"))
	assert.Equal(t, ServiceApproach, classify("1056", "HONG KONG RDR"))
	assert.Equal(t, ServiceDelivery, classify("1053", "INCHEON CLD"))
	assert.Equal(t, ServiceDelivery, classify("1053", "CLR"))
	// DEL here is part of a place name.
	assert.Equal(t, ServiceApproach, classify("1055", "DEL RIO APP"))

	// Whose broadcast it is, whichever way round it is written.
	for _, label := range []string{"Los Angeles Arrival ATIS", "Atlanta Departure ATIS", "ATIS Arrival", "D-ATIS(DEP)"} {
		assert.Equal(t, ServiceATIS, classify("1050", label), label)
	}
	assert.Equal(t, ServiceTower, classify("1054", "TOWER/ATIS"), "a tower that broadcasts on its own channel")
	assert.Equal(t, ServiceDelivery, classify("1052", "CLNC DEL"))
	assert.Equal(t, ServiceDelivery, classify("1052", "DEL"))
}
