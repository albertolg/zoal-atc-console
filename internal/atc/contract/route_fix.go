package contract

import "strings"

// routeKeywords are the words a route string uses that are not places.
var routeKeywords = map[string]bool{
	"DCT": true, "DIRECT": true, "SID": true, "STAR": true,
	"IFR": true, "VFR": true, "AS": true, "FILED": true,
}

// FirstRouteFix is the first point on a filed route, or empty when the string
// names none. A token that is not clearly a fix is skipped rather than guessed
// at.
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
// They are told apart by shape. A fix is letters only: five for an RNAV
// waypoint, two or three for a navaid. Airways (Q806, UL607) and procedures
// (CYOW4, TICAT1) carry digits, so any digit disqualifies a token.
//
// Four letters are excluded because an ICAO identifier at the head or tail of a
// route is the field it leaves or lands at.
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
