package departure

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestFirstFixOnAFiledRoute(t *testing.T) {
	for route, want := range map[string]string{
		// The live flight: the first token is a keyword, the second is the fix,
		// and everything after it is an airway or a procedure.
		"DCT TUKIR Q806 ILUSI TICAT1": "TUKIR",
		// No keyword in front of it.
		"TUKIR Q806 ILUSI": "TUKIR",
		// A navaid rather than a waypoint.
		"DCT YOW V300 MSS": "YOW",
		// A SID at the head is a procedure, not a place.
		"CYOW4 TUKIR Q806": "TUKIR",
		// Airports at both ends are neither.
		"CYOW DCT TUKIR Q806 ILUSI CYHM": "TUKIR",
		// Lower case, and punctuation the transcriber or the filer left behind.
		"dct tukir, q806": "TUKIR",
		// Nothing this position can pick out.
		"":               "",
		"DCT":            "",
		"Q806 J54 UL607": "",
		"CYOW CYHM":      "",
	} {
		if got := contract.FirstRouteFix(route); got != want {
			t.Errorf("contract.FirstRouteFix(%q) = %q, want %q", route, got, want)
		}
	}
}

func TestAnAirwayOrProcedureIsNotAPoint(t *testing.T) {
	for _, token := range []string{"Q806", "V314", "J54", "UL607", "CYOW4", "TICAT1", "DCT", "CYOW"} {
		if contract.NamesRouteFix(token) {
			t.Errorf("%q was taken for a fix", token)
		}
	}
	for _, token := range []string{"TUKIR", "ILUSI", "YOW", "MSS", "OW"} {
		if !contract.NamesRouteFix(token) {
			t.Errorf("%q was not taken for a fix", token)
		}
	}
}
