package readback

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Names through a speech recogniser.
//
// A recogniser may bend a name ("DENDS4" for DEANS four) or run the last letter
// of one spelled in phonetics into its number ("Delta Echo Alpha November,
// SYRIA4"). A name that is audibly the same name is not a readback error. The
// allowance is only for the letters in a name. A number must match exactly.

// letterOf is the letter a phonetic word stands for. The recogniser is allowed
// a misspelling with the same first letter and close in spelling: "SYRIA" is
// Sierra. The alphabet is contract's; how far a word may be bent is decided
// here.
func letterOf(word string) (rune, bool) {
	word = strings.ToUpper(word)
	if letter, known := contract.SpelledLetter(word); known {
		return rune(letter[0]), true
	}
	if len(word) < 4 {
		return 0, false
	}
	for spelled, letter := range contract.SpellingAlphabet() {
		if spelled[0] == word[0] && contract.EditDistance(spelled, word) <= 3 {
			return rune(letter[0]), true
		}
	}
	return 0, false
}

var instructionName = regexp.MustCompile(`\b[A-Z]{3,5}\b`)

// spellNames rewrites a name the controller said, where the pilot spelled it in
// phonetics, as the name: "Delta Echo Alpha November Sierra four" and "Delta
// Echo Alpha November, SYRIA4" are both "DEANS4" when the instruction said
// DEANS. Only names the instruction carries are rewritten, so a taxi route read
// as "Bravo, Charlie, Echo" stays three taxiways.
func spellNames(heard, instruction string) string {
	names := instructionName.FindAllString(instruction, -1)
	if len(names) == 0 {
		return heard
	}
	tokens := strings.Fields(heard)
	for _, name := range names {
		for start := 0; start < len(tokens); start++ {
			var letters []rune
			end := start
			for end < len(tokens) && len(letters) < len(name) {
				letter, ok := phoneticToken(tokens[end])
				if !ok {
					break
				}
				letters = append(letters, letter)
				end++
			}
			if len(letters) < 2 {
				continue
			}
			digits := ""
			switch {
			case string(letters) == name:
				if end < len(tokens) {
					if number, ok := spokenDigitWord(trimPunctuation(tokens[end])); ok {
						digits, end = number, end+1
					}
				}
			case len(letters) == len(name)-1 && string(letters) == name[:len(name)-1] && end < len(tokens):
				// The last letter run into the number: "SYRIA4".
				word, number := splitTrailingDigits(trimPunctuation(tokens[end]))
				letter, ok := letterOf(word)
				if !ok || letter != rune(name[len(name)-1]) {
					continue
				}
				digits, end = number, end+1
			default:
				continue
			}
			replaced := append(append([]string{}, tokens[:start]...), name+digits)
			tokens = append(replaced, tokens[end:]...)
		}
	}
	return strings.Join(tokens, " ")
}

func phoneticToken(token string) (rune, bool) {
	word := strings.ToUpper(trimPunctuation(token))
	letter, known := contract.SpelledLetter(word)
	if !known {
		return 0, false
	}
	return rune(letter[0]), true
}

func trimPunctuation(token string) string {
	return strings.TrimFunc(token, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' })
}

func splitTrailingDigits(token string) (string, string) {
	cut := len(token)
	for cut > 0 && token[cut-1] >= '0' && token[cut-1] <= '9' {
		cut--
	}
	return token[:cut], token[cut:]
}

var digitWords = map[string]string{
	"ZERO": "0", "ONE": "1", "TWO": "2", "THREE": "3", "TREE": "3", "FOUR": "4", "FOWER": "4",
	"FIVE": "5", "FIFE": "5", "SIX": "6", "SEVEN": "7", "EIGHT": "8", "NINE": "9", "NINER": "9",
}

func spokenDigitWord(token string) (string, bool) {
	if token != "" && strings.Trim(token, "0123456789") == "" {
		return token, true
	}
	digit, ok := digitWords[strings.ToUpper(token)]
	return digit, ok
}

// nameMatch is how a heard name compares with the expected one: the same name,
// near enough to ask again, or a different name.
type nameMatch int

const (
	differentName nameMatch = iota
	nearName
	sameName
)

// nameFillers are the words a model quotes around a name.
var nameFillers = map[string]bool{"THE": true, "ARRIVAL": true, "DEPARTURE": true, "VIA": true, "DIRECT": true, "STAR": true, "SID": true}

// compareNames compares an expected and a heard value that are both names:
// letters, then at most a number, with at least spokenNameLetters expected.
// Where both have a number, it must be the same. The letters must share the
// first letter and be within two edits of each other to be the same name (DENDS
// for DEANS), or within three to be worth asking again (DINGS). Anything that
// is not a name is a different value here, and stays the model's verdict.
func compareNames(expected, heard string) nameMatch {
	wantLetters, wantDigits, wantOK := asName(expected)
	gotLetters, gotDigits, gotOK := asName(heard)
	if !wantOK || !gotOK || len(wantLetters) < spokenNameLetters || wantLetters[0] != gotLetters[0] {
		return differentName
	}
	if wantDigits != "" && gotDigits != "" && wantDigits != gotDigits {
		return differentName
	}
	switch distance := contract.EditDistance(wantLetters, gotLetters); {
	case distance <= 2:
		return sameName
	case distance == 3:
		return nearName
	}
	return differentName
}

// spokenNameLetters is the shortest name that is said as a word and so can be
// bent as one. A four-letter airport identifier is read letter by letter, and
// CYUL for CYYZ is another airport, not a mishearing.
const spokenNameLetters = 5

// asName splits a value into a name's letters and its number.
func asName(value string) (string, string, bool) {
	var letters, digits strings.Builder
	for token := range strings.FieldsSeq(strings.ToUpper(value)) {
		token = trimPunctuation(token)
		if token == "" || nameFillers[token] {
			continue
		}
		if digit, ok := spokenDigitWord(token); ok {
			digits.WriteString(digit)
			continue
		}
		word, number := splitTrailingDigits(token)
		if strings.Trim(word, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" || digits.Len() > 0 || letters.Len() > 0 {
			return "", "", false
		}
		letters.WriteString(word)
		digits.WriteString(number)
	}
	if letters.Len() < 3 {
		return "", "", false
	}
	return letters.String(), digits.String(), true
}
