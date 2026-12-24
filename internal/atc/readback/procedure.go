package readback

import (
	"regexp"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Another procedure's name is not a readback of this one. On its own corpus
// the model called "descend via the MERIT four arrival" a readback of "descend
// via the DEANS four arrival" two runs in three. A pilot flying an arrival
// they were not given descends on somebody else's constraints.
//
// The names rule (names.go) lets a name through that the transcriber bent,
// DENDS for DEANS; this is its other half. When the pilot's words name an
// arrival or departure, as a name, a number and the kind, and that name is
// not the controller's under the same allowance, the readback is incorrect,
// whatever the model said. It is decided only when a different name is
// plainly there. A procedure left out, a name with no number, or one the
// pilot was spelling stays the model's, because this only ever turns
// "correct" into "incorrect".

// procedureSaid is a procedure in the controller's words, once they are
// numerals: "DEANS 4 arrival", "BINI3C departure".
var procedureSaid = regexp.MustCompile(`\b([A-Z]{3,6}) ?([0-9][A-Z]?) (?i:(arrival|departure))\b`)

// procedureHeard is one in the pilot's: the number may be a word, "MERIT four
// arrival", or run into the name, "DENDS4 arrival".
var procedureHeard = regexp.MustCompile(`(?i)\b([A-Z]{3,10}) ?([0-9]|zero|one|two|three|tree|four|fower|five|fife|six|seven|eight|niner|nine)([A-Z]?) (arrival|departure)\b`)

// otherProcedure reports a procedure named in the pilot's words that is not
// the one the controller gave, with the element and the procedure as said.
// The element is "procedure" for an arrival and a departure alike, the word
// the model itself uses for it.
func otherProcedure(said, heard string) (element, expected string, other bool) {
	given := procedureSaid.FindStringSubmatch(said)
	if given == nil {
		return "", "", false
	}
	name, number, kind := strings.ToUpper(given[1]), strings.ToUpper(given[2]), strings.ToLower(given[3])
	expected = name + number + " " + kind
	if strings.Contains(strings.ToUpper(heard), name) {
		// The controller's name is there, whatever else is.
		return "", "", false
	}
	for _, match := range procedureHeard.FindAllStringSubmatchIndex(heard, -1) {
		if strings.ToLower(heard[match[8]:match[9]]) != kind {
			continue
		}
		got := strings.ToUpper(heard[match[2]:match[3]])
		if nameFillers[got] || procedureFillers[got] {
			continue
		}
		if _, spelled := phoneticToken(got); spelled || spelledBefore(heard[:match[0]]) {
			// "Delta Echo, SYRIA4 arrival": a name being spelled, and the
			// spelling is the model's to read.
			continue
		}
		digit, _ := spokenDigitWord(strings.ToUpper(heard[match[4]:match[5]]))
		heardNumber := digit + strings.ToUpper(heard[match[6]:match[7]])
		if got == name || compareNames(name+number, got+heardNumber) != differentName {
			continue
		}
		if len(name) < spokenNameLetters && got[0] == name[0] && contract.EditDistance(got, name) <= 1 {
			// A short name is spelled rather than said, and this rule is not
			// the place to argue one letter of it.
			continue
		}
		return "procedure", expected, true
	}
	return "", "", false
}

// procedureFillers are words that come before a procedure's number without
// being its name: "the four arrival" names no arrival.
var procedureFillers = map[string]bool{"FOR": true, "AND": true, "THAT": true, "THIS": true, "RUNWAY": true}

// spelledBefore reports the word just before a name being a phonetic letter.
func spelledBefore(before string) bool {
	tokens := strings.Fields(before)
	if len(tokens) == 0 {
		return false
	}
	_, spelled := phoneticToken(tokens[len(tokens)-1])
	return spelled
}
