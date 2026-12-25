package readback

import (
	"regexp"
	"strings"
)

// A hold short must be read back (FAA JO 7110.65 3-7-2 b), so a taxi readback
// without one is never correct. Models do call such a readback correct, and
// accepting it risks a runway incursion, so the presence of the hold short is
// decided in code.
//
// Only its absence is decided here. A hold short read back with the wrong
// runway is a difference in value and stays the model's to judge. The rule only
// turns "correct" into "incorrect", and it is generous because the transcriber
// bends words: "hold" or "short" anywhere counts as the hold short being there.
// A false alarm costs the pilot one "read back hold short instructions".

// holdShortSaid finds the controller's hold short of a runway, as said.
var holdShortSaid = regexp.MustCompile(`(?i)\bhold short (?:of )?runway [^,.;]+`)

// holdShortHeard is any trace of a hold short in what the pilot said:
// "holding short", "hold-short", "holdshort", "whole short".
var holdShortHeard = regexp.MustCompile(`(?i)hold|short`)

// holdShortDropped reports that the controller said a runway hold short and
// the pilot's words carry no sign of one, with the hold short as said.
func holdShortDropped(said, heard string) (string, bool) {
	expected := holdShortSaid.FindString(said)
	if expected == "" {
		return "", false
	}
	if holdShortHeard.MatchString(heard) {
		return "", false
	}
	return strings.TrimSpace(expected), true
}
