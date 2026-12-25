package readback

import (
	"regexp"
	"strings"
)

// A transponder code must be read back as a code. A model may accept "departure
// frequency one two eight point four seven seven six" for "departure frequency
// 128.4776, squawk 4776" because the four digits are in it, so the presence of
// the code is decided in code.
//
// Only its absence is decided here. A code read back with a digit wrong is a
// difference in value and stays the model's to judge. The rule only turns
// "correct" into "incorrect", and it is generous: the word "squawk", anything
// the transcriber makes of it, or the four digits anywhere outside a frequency
// count as the code being there.

// squawkSaid is the controller's code, after the controller's words are
// written as numerals: "squawk 4776".
var squawkSaid = regexp.MustCompile(`(?i)\bsquawk ([0-7]{4})\b`)

// squawkHeard is any trace of the word in the pilot's words: "squawk",
// "squawking", "squat", or "code" or "transponder" said instead.
var squawkHeard = regexp.MustCompile(`(?i)squa|transponder|\bcode\b`)

// frequencyHeard is a frequency in the pilot's words once their digits are
// numerals: "128.4776", "128 point 4776", "120 decimal 8".
var frequencyHeard = regexp.MustCompile(`(?i)\d{2,3} ?(?:\.|point|decimal) ?\d+`)

// squawkDropped reports that the controller assigned a code and the pilot's
// words carry no sign of it, with the code as said.
func squawkDropped(said, heard string) (string, bool) {
	match := squawkSaid.FindStringSubmatch(said)
	if match == nil {
		return "", false
	}
	if squawkHeard.MatchString(heard) {
		return "", false
	}
	outside := frequencyHeard.ReplaceAllString(heardDigits(heard), " ")
	if strings.Contains(outside, match[1]) {
		return "", false
	}
	return match[1], true
}

// heardDigits writes the pilot's digits as numerals and runs a number said
// digit by digit together: "four seven seven six" and "4-7-7-6" are "4776",
// "one two eight point four" is "128 point 4". Every other word stays.
func heardDigits(heard string) string {
	var out strings.Builder
	digits := false
	for token := range strings.FieldsSeq(strings.ReplaceAll(heard, "-", " ")) {
		word := strings.ToUpper(strings.TrimRight(token, ",.;:!?"))
		trailing := token[len(strings.TrimRight(token, ",.;:!?")):]
		digit, isDigit := digitWords[word]
		if !isDigit && word != "" && strings.Trim(word, "0123456789.") == "" {
			digit, isDigit = word, true
		}
		switch {
		case isDigit && digits:
			out.WriteString(digit)
		case isDigit:
			out.WriteString(" " + digit)
		default:
			out.WriteString(" " + token)
		}
		digits = isDigit
		if trailing != "" && isDigit {
			// A comma ends the number: "one, four" is two of them.
			out.WriteString(trailing)
			digits = false
		}
	}
	return out.String()
}
