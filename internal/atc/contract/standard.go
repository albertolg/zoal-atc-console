package contract

import "strings"

// Whose air traffic order a facility works to.
//
// Phraseology follows the state: "climb and maintain" and "one two four point
// six five" are the FAA's, "climb to flight level one two zero" and "one two
// four decimal six five" are ICAO's. Which order applies is read from the
// country apt.dat gives for the field. What each role says under a standard
// stays in the role. docs/national-standards.md has the differences.

// Standard is one state's air traffic order.
type Standard string

const (
	// StandardUnknown is a field that names no country, or one typed by hand
	// that cannot be read. It is not ICAO: such a field keeps each role's
	// default wording, which is North American.
	StandardUnknown Standard = ""
	// StandardFAA is FAA JO 7110.65 and the AIM.
	StandardFAA Standard = "faa"
	// StandardCanada is NAV CANADA's order and the TC AIM.
	StandardCanada Standard = "canada"
	// StandardUK is CAA CAP 413, which is ICAO with the United Kingdom's
	// differences, such as "climb flight level eight zero" with no "to".
	StandardUK Standard = "uk"
	// StandardICAO is PANS-ATM (Doc 4444) and Annex 10, which most of the
	// world's orders are, and which SERA made law across the EU.
	StandardICAO Standard = "icao"
)

// standards is every country whose order is not ICAO's. Everything else the
// dataset names is worked to ICAO.
var standards = map[string]Standard{
	"USA": StandardFAA,
	// United States territories, where the FAA provides the service.
	"PRI": StandardFAA, "GUM": StandardFAA, "VIR": StandardFAA,
	"ASM": StandardFAA, "MNP": StandardFAA,
	"CAN": StandardCanada,
	// The United Kingdom and the Crown Dependencies, whose units work to
	// CAP 413.
	"GBR": StandardUK, "GGY": StandardUK, "JEY": StandardUK, "IMN": StandardUK,
}

// StandardOf is whose order a field with this published country works to.
//
// Only the alpha-3 form the dataset leads with is read ("CAN Canada"). A field
// with "U.S." typed by hand is unknown rather than guessed at.
func StandardOf(country string) Standard {
	code := CountryCode(country)
	if code == "" {
		return StandardUnknown
	}
	if standard, listed := standards[code]; listed {
		return standard
	}
	return StandardICAO
}

// Standard is whose order this field works to.
func (a *Airport) Standard() Standard { return StandardOf(a.Country) }

// CountryCode is the ISO 3166-1 alpha-3 code the dataset leads a country field
// with, upper-cased, or nothing when it does not lead with one.
func CountryCode(country string) string {
	field, _, _ := strings.Cut(strings.TrimSpace(country), " ")
	if len(field) != 3 {
		return ""
	}
	field = strings.ToUpper(field)
	for _, char := range field {
		if char < 'A' || char > 'Z' {
			return ""
		}
	}
	return field
}

// ICAOFamily reports a standard whose wording is ICAO's: ICAO itself, and the
// UK's, which differs from it in only a few places.
func (s Standard) ICAOFamily() bool { return s == StandardICAO || s == StandardUK }

// SpokenUnder is a channel as this standard says it: "point" in North America
// (7110.65 2-4-17) and "decimal" under ICAO and the UK (Annex 10 Vol II
// 5.2.1.4.1.4, SERA.14035(a)(6)). A field with no known standard keeps
// "point".
func (f FrequencyHz) SpokenUnder(standard Standard) string {
	spoken := f.Spoken()
	if standard.ICAOFamily() {
		return strings.Replace(spoken, " point ", " decimal ", 1)
	}
	return spoken
}
