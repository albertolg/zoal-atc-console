package readback

import (
	"regexp"
	"strings"
)

// A hold short is read back, always (FAA JO 7110.65 3-7-2 b),
// and a readback with no hold short in it is never correct, whatever else it
// has. The model said otherwise on its own corpus: "runway two five via
// charlie alpha bravo, test one two three", against a taxi ending "hold short
// of runway 14", was judged correct, and so was a follow read back without
// the hold short. A taxi readback that leaves the runway out, accepted, is a
// runway incursion this console confirmed.
//
// So that one question is answered here rather than by the model: did the
// controller say "hold short of runway", and is the hold short anywhere in
// the pilot's words? Only the words' presence is decided. A hold short read
// back with the wrong runway is a difference in value, and stays the model's
// to judge. The test is generous to the pilot, because the transcriber bends
// words and this rule only ever turns "correct" into "incorrect": "hold" or
// "short" anywhere is taken as the hold short being there. Getting it wrong
// that way costs the pilot one "read back hold short instructions".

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
