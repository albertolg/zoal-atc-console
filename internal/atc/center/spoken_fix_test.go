package center

import (
	"strings"
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Off Vancouver Center cleared "proceed direct UQQ" and the voice said the
// identifier as one word. A navaid is spelled; a five-letter waypoint is not.
func TestSpokenFixSpellsANavaidAndSaysAWaypoint(t *testing.T) {
	for ident, want := range map[string]string{
		"UQQ":   "Uniform Quebec Quebec",
		"yow":   "Yankee Oscar Whiskey",
		"ANTEG": "ANTEG",
		"UU922": "Uniform Uniform niner two two",
	} {
		if got := spokenFix(ident).In(contract.LanguageEnglish); got != want {
			t.Errorf("spokenFix(%q) = %q, want %q", ident, got, want)
		}
	}
}

func TestDirectWordsSpellANavaid(t *testing.T) {
	got := directWords("ACA252", "UQQ", false, true).In(contract.LanguageEnglish)
	if want := "proceed direct Uniform Quebec Quebec"; !strings.Contains(got, want) {
		t.Fatalf("direct to UQQ said %q, want it to contain %q", got, want)
	}
}
