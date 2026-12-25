package readback

import (
	"regexp"
	"slices"
	"strings"
)

// A level must be read back. ICAO Doc 4444 4.5.7.5.1 lists "level instructions"
// among what "shall always be read back". The FAA is less direct: the
// controller is to "ensure that items read back are correct" (JO 7110.65
// 2-4-3), and the AIM (4-4-7) asks pilots to read back the parts of a clearance
// that assign an altitude. Models do call a readback with no level in it
// correct, so its presence is decided in code.
//
// Only its absence is decided here. A level read back wrong is a difference in
// value and stays the model's to judge. The rule only turns "correct" into
// "incorrect", and it is generous: the words "level", "thousand" and "hundred",
// or the level's own number anywhere outside a frequency, count as the level
// being there. A false alarm costs the pilot one "negative" and the instruction
// again.

// levelSaid is a level the controller assigned, after the words are written as
// numerals: "climb and maintain 13000", "descend to 4000 feet", "descend via
// STAR to 3000 feet", "maintain 3000", "climb flight level 80". A speed
// ("maintain 170 knots") is not a level, and neither is what to expect.
var levelSaid = regexp.MustCompile(`(?i)\b(?:climb|descend|maintain)(?: and maintain| via STAR to| to)? (flight level |FL ?)?(\d{2,5})\b( knots)?`)

// levelHeard is any word of a level in the pilot's words, or a climb, descent
// or "maintain" with a number after it. The number may be in any form the
// transcriber writes, such as "1/2000" for twelve thousand. Whether it is the
// right number is the model's to judge.
var levelHeard = regexp.MustCompile(`(?i)\blevel\b|thousand|hundred|\bFL ?\d|\b(?:climb|descend|maintain)\w*(?:\s+and\s+maintain)?\s+\S*\d`)

// groupedDigits is a number the transcriber wrote with a separator in it:
// "13,000".
var groupedDigits = regexp.MustCompile(`(\d),(\d{3})`)

// levelDropped reports that the controller assigned a level and the pilot's
// words carry no sign of it, with the level as said.
func levelDropped(said, heard string) (string, bool) {
	var level, digits string
	for _, match := range levelSaid.FindAllStringSubmatch(said, -1) {
		if match[3] != "" {
			continue
		}
		level, digits = strings.TrimSpace(match[1]+match[2]), match[2]
		break
	}
	if level == "" {
		return "", false
	}
	if levelHeard.MatchString(heard) {
		return "", false
	}
	// The level's own number, whole: "13000", "13,000", "one three zero zero
	// zero", or "370" for a flight level. It is never matched inside another
	// number, so the "123" of a callsign is not the "3" of three thousand. "13
	// thousand" already matched on its word.
	outside := frequencyHeard.ReplaceAllString(heardDigits(groupedDigits.ReplaceAllString(heard, "$1$2")), " ")
	if slices.Contains(wholeNumber.FindAllString(outside, -1), digits) {
		return "", false
	}
	return level, true
}

// wholeNumber is a number in the pilot's words once their digits are
// numerals.
var wholeNumber = regexp.MustCompile(`\d+`)
