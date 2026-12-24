package runtime

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// names reports whether a transmission names an aircraft the way a controller
// says its callsign rather than the way it is written.
//
// A role says DAL141 as "Delta one forty-one" and AC21 as "Alpha Charlie two
// one" (FAA JO 7110.65 2-4-20), so the written callsign is not in the text and
// the check that every transmission names its addressee has to read the words
// back into one. This reads them without deciding anything about the aircraft:
// the operator's telephony becomes its designator, the alphabet becomes
// letters, and numbers said in groups or one digit at a time become digits.
// The written callsign has to come out of that whole.
func names(text, callsign string, telephony contract.Telephony) bool {
	want := compactCallsign(callsign)
	if want == "" {
		return false
	}
	return strings.Contains(spokenAsWritten(text, want, telephony), want)
}

func compactCallsign(value string) string {
	var out strings.Builder
	for _, char := range strings.ToUpper(value) {
		if (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') {
			out.WriteRune(char)
		}
	}
	return out.String()
}

// spokenAsWritten turns a transmission into the run of letters and digits it
// spells, with the operator's telephony read as its designator.
func spokenAsWritten(text, callsign string, telephony contract.Telephony) string {
	upper := strings.ReplaceAll(strings.ToUpper(text), "X-RAY", "XRAY")
	tokens, broken := spokenTokens(upper)
	var operator []string
	designator := ""
	if telephony != nil && len(callsign) > 3 {
		if spoken, published := telephony.Telephony(callsign[:3]); published {
			designator = callsign[:3]
			// Split as the words are: EX-FLIGHT is said as two (XFL), and
			// kept whole it matched nothing and refused the transmission.
			operator, _ = spokenTokens(strings.ReplaceAll(strings.ToUpper(spoken), "X-RAY", "XRAY"))
		}
	}
	var out strings.Builder
	for index := 0; index < len(tokens); index++ {
		if broken[index] {
			// A callsign is said in one breath: nothing spans a comma.
			out.WriteByte('|')
		}
		if len(operator) > 0 && index+len(operator) <= len(tokens) &&
			sameWords(tokens[index:index+len(operator)], operator) && unbroken(broken[index+1:index+len(operator)]) {
			out.WriteString(designator)
			index += len(operator) - 1
			continue
		}
		token := tokens[index]
		if letter, ok := contract.SpelledLetter(token); ok {
			out.WriteString(letter)
			continue
		}
		if digit, ok := spokenDigitWords[token]; ok {
			out.WriteString(digit)
			continue
		}
		if teen, ok := spokenTeens[token]; ok {
			out.WriteString(teen)
			continue
		}
		if tens, ok := spokenTens[token]; ok {
			if index+1 < len(tokens) && !broken[index+1] {
				if unit, ok := spokenDigitWords[tokens[index+1]]; ok && unit != "0" {
					out.WriteString(tens + unit)
					index++
					continue
				}
			}
			out.WriteString(tens + "0")
			continue
		}
		switch token {
		case "HUNDRED":
			out.WriteString("00")
			continue
		case "THOUSAND":
			out.WriteString("000")
			continue
		}
		out.WriteString(token)
	}
	return out.String()
}

// spokenTokens splits a transmission into its words, and marks each word that
// follows punctuation rather than only a space or a hyphen. "United nineteen
// forty, one zero miles" is UAL1940 and then ten miles: read straight through,
// the tens word took the next unit and it was UAL1941, refused as naming
// nobody, and the refusal restarted every Approach position (#1270).
func spokenTokens(upper string) ([]string, []bool) {
	var tokens []string
	var broken []bool
	var word strings.Builder
	punctuated := false
	for _, char := range upper {
		if (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') {
			word.WriteRune(char)
			continue
		}
		if word.Len() > 0 {
			tokens = append(tokens, word.String())
			broken = append(broken, punctuated && len(tokens) > 1)
			word.Reset()
			punctuated = false
		}
		// An apostrophe is inside a word (COTE D'IVOIRE), never between
		// clauses, so it breaks nothing.
		if char != ' ' && char != '-' && char != '\t' && char != '\'' && char != '\u2019' {
			punctuated = true
		}
	}
	if word.Len() > 0 {
		tokens = append(tokens, word.String())
		broken = append(broken, punctuated && len(tokens) > 1)
	}
	return tokens, broken
}

func unbroken(marks []bool) bool {
	for _, mark := range marks {
		if mark {
			return false
		}
	}
	return true
}

func sameWords(a, b []string) bool {
	for index := range b {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

var (
	spokenDigitWords = map[string]string{
		"ZERO": "0", "ONE": "1", "TWO": "2", "THREE": "3", "TREE": "3", "FOUR": "4", "FOWER": "4",
		"FIVE": "5", "FIFE": "5", "SIX": "6", "SEVEN": "7", "EIGHT": "8", "NINE": "9", "NINER": "9",
	}
	spokenTeens = map[string]string{
		"TEN": "10", "ELEVEN": "11", "TWELVE": "12", "THIRTEEN": "13", "FOURTEEN": "14",
		"FIFTEEN": "15", "SIXTEEN": "16", "SEVENTEEN": "17", "EIGHTEEN": "18", "NINETEEN": "19",
	}
	spokenTens = map[string]string{
		"TWENTY": "2", "THIRTY": "3", "FORTY": "4", "FIFTY": "5",
		"SIXTY": "6", "SEVENTY": "7", "EIGHTY": "8", "NINETY": "9",
	}
)
