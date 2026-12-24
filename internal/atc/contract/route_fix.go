package contract

import "strings"

// routeKeywords are the words a route string uses that are not places.
var routeKeywords = map[string]bool{
	"DCT": true, "DIRECT": true, "SID": true, "STAR": true,
	"IFR": true, "VFR": true, "AS": true, "FILED": true,
}

// FirstRouteFix is the first point on a filed route, or empty when the string
// names none that can be picked out.
//
// It is deliberately conservative. A token it cannot confidently call a fix is
// skipped rather than guessed at: no answer is better than something misread.
func FirstRouteFix(route string) string {
	for token := range strings.FieldsSeq(strings.ToUpper(route)) {
		token = strings.Trim(token, ".,;")
		if NamesRouteFix(token) {
			return token
		}
	}
	return ""
}

// NamesRouteFix reports whether an upper-case route token is a fix rather than
// an airway, a procedure or a word.
//
// The three are told apart by their shape, which is the only thing available in
// a route string and is enough. A fix is letters and nothing else: five for an
// RNAV waypoint, two or three for a navaid. An airway carries digits after its
// letters — Q806, V314, J54, UL607 — and so does a procedure, which is a name
// with a revision number stuck to it: CYOW4, TICAT1. So a digit anywhere in the
// token disqualifies it, which costs nothing real and refuses the two things
// that would otherwise be mistaken for places.
//
// Airports are excluded by length. A four-letter ICAO identifier at the head or
// tail of a route is the field it leaves or lands at.
func NamesRouteFix(token string) bool {
	if len(token) < 2 || len(token) > 5 || len(token) == 4 || routeKeywords[token] {
		return false
	}
	for _, char := range token {
		if char < 'A' || char > 'Z' {
			return false
		}
	}
	return true
}
