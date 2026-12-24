package readback

import (
	"regexp"
	"slices"
	"strings"
)

// A level is read back, always. Doc 4444 4.5.7.5.1 lists "level instructions"
// among what "shall always be read back". The FAA's order says it less
// directly: the controller is to "ensure that items read back are correct"
// (JO 7110.65 2-4-3), and the AIM (4-4-7) asks pilots to read back the parts
// of a clearance that assign an altitude. A level an aircraft never confirmed
// is one it may be flying through. Out of Ottawa on
// 20 November AC42 was told "climb and maintain one three thousand, fly
// heading zero five five, vectors to TAKOL", answered "fly heading 055 vectors
// to TACO", and the model called that correct.
//
// So, as with the hold short and the code, one question is answered here
// rather than by the model: did the controller assign a level, and is there
// any trace of it in the pilot's words? Only the level's absence is decided.
// A level read back wrong is a difference in value, and stays the model's to
// judge. The test is generous, because this rule only ever turns "correct"
// into "incorrect": the words "level", "thousand" and "hundred", or the
// level's own number anywhere outside a frequency, are taken as the level
// being there. Getting it wrong that way costs the pilot one "negative" and
// the instruction again.

// levelSaid is a level the controller assigned, after its words are written
// as numerals: "climb and maintain 13000", "descend to 4000 feet", "descend
// via STAR to 3000 feet", "maintain 3000", "climb flight level 80". A speed
// ("maintain 170 knots") is not a level, and neither is what to expect.
var levelSaid = regexp.MustCompile(`(?i)\b(?:climb|descend|maintain)(?: and maintain| via STAR to| to)? (flight level |FL ?)?(\d{2,5})\b( knots)?`)

// levelHeard is any word of a level in the pilot's, or a climb, descent or
// "maintain" with a number after it, however the transcriber wrote the
// number: out of Ottawa twelve thousand came back as "Climb and maintain
// 1/2000". Whether it is the right number is the model's to judge.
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
	// zero", or "370" for a flight level. Never inside another number, so the
	// "123" of a callsign is not the "3" of three thousand; "13 thousand" is
	// already taken by its word.
	outside := frequencyHeard.ReplaceAllString(heardDigits(groupedDigits.ReplaceAllString(heard, "$1$2")), " ")
	if slices.Contains(wholeNumber.FindAllString(outside, -1), digits) {
		return "", false
	}
	return level, true
}

// wholeNumber is a number in the pilot's words once their digits are
// numerals.
var wholeNumber = regexp.MustCompile(`\d+`)
