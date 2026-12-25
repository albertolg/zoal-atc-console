package ground

import (
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A taxi route read back with a taxiway left out.
//
// The route is on what Ground requires back (taxiMustComeBack), but the model
// that checks readbacks misses this case: "Echo Yankee, Victor" for "Echo
// Yankee, Echo, Victor" still contains an Echo. So it is checked here as
// letters.
//
// The check is narrow. It applies only when the pilot read a route back after
// "via", every taxiway they said is one Ground gave, in Ground's order, and
// some are missing. Anything else is left to the model.

// droppedTaxiways reports a route read back with taxiways missing, and the
// route as the pilot said it.
func droppedTaxiways(route []string, transcript string) (heard string, dropped bool) {
	// Only the letters and digits of each name, which is all routeLetters keeps
	// of what the pilot said: "14/32" is read back as 1432.
	want := strings.ToUpper(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, strings.Join(route, "")))
	if want == "" {
		return "", false
	}
	said := routeLetters(transcript)
	if said == "" || said == want {
		return said, false
	}
	return said, subsequence(said, want)
}

// routeLetters is the run of taxiway letters and digits a pilot said after
// "via", up to the first word that is not part of a taxiway name.
func routeLetters(transcript string) string {
	words := strings.FieldsFunc(strings.ToLower(transcript), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-'
	})
	start := -1
	for i, word := range words {
		if word == "via" {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return ""
	}
	var out strings.Builder
	for _, word := range words[start:] {
		if word == "and" || word == "then" || word == "runway" {
			// "runway" introduces a leg along one, "via Echo, runway three
			// two"; the route keeps only its number.
			continue
		}
		letters, ok := taxiwayWord(word)
		if !ok {
			// The side of a parallel is part of the runway's name, as the route
			// writes it: "runway zero six right" is 06R, not the end of the
			// route.
			if side, sided := runwaySides[word]; sided && out.Len() > 0 && endsInDigit(out.String()) {
				out.WriteString(side)
				continue
			}
			break
		}
		out.WriteString(letters)
	}
	return out.String()
}

// taxiwayWord is one spoken word of a taxiway name as the letters and digits
// it stands for: a phonetic letter, a phonetic letter the recogniser bent by a
// letter ("Vector" for Victor), a digit, or a written identifier ("B4").
func taxiwayWord(word string) (string, bool) {
	if letter, ok := contract.SpelledLetter(word); ok {
		return letter, true
	}
	if digit, ok := spokenDigitValues[word]; ok {
		return digit, true
	}
	if strings.Trim(word, "0123456789") == "" {
		return word, true
	}
	if len(word) <= 3 && isIdentifier(word) {
		return strings.ToUpper(word), true
	}
	if len(word) >= 5 {
		// The alphabet is keyed upper case, and the word was lower-cased with
		// the whole transcript.
		spoken := strings.ToUpper(word)
		for candidate, letter := range contract.SpellingAlphabet() {
			if len(candidate) >= 5 && candidate[0] == spoken[0] && withinOneEdit(spoken, candidate) {
				return letter, true
			}
		}
	}
	return "", false
}

func isIdentifier(word string) bool {
	hasLetter := false
	for _, r := range word {
		switch {
		case r >= 'a' && r <= 'z':
			hasLetter = true
		case r >= '0' && r <= '9':
		default:
			return false
		}
	}
	// A lone word like "to" or "via" is English; a taxiway written as letters
	// is one or two of them, or letters with a number.
	return hasLetter && (len(word) == 1 || strings.ContainsAny(word, "0123456789") ||
		(len(word) == 2 && word != "to" && word != "on" && word != "of" && word != "at" && word != "is" && word != "in"))
}

// subsequence reports that every character of short appears in long, in order.
func subsequence(short, long string) bool {
	i := 0
	for j := 0; j < len(long) && i < len(short); j++ {
		if short[i] == long[j] {
			i++
		}
	}
	return i == len(short)
}

// withinOneEdit reports two words one substitution, insertion or deletion
// apart.
func withinOneEdit(a, b string) bool {
	if a == b {
		return true
	}
	if d := len(a) - len(b); d > 1 || d < -1 {
		return false
	}
	i, j, edits := 0, 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			i, j = i+1, j+1
			continue
		}
		edits++
		if edits > 1 {
			return false
		}
		switch {
		case len(a) > len(b):
			i++
		case len(a) < len(b):
			j++
		default:
			i, j = i+1, j+1
		}
	}
	return edits+(len(a)-i)+(len(b)-j) <= 1
}

var spokenDigitValues = map[string]string{
	"zero": "0", "one": "1", "two": "2", "three": "3", "tree": "3", "four": "4", "fower": "4",
	"five": "5", "fife": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "niner": "9",
}

// runwaySides is the side of a parallel as said and as written.
var runwaySides = map[string]string{"left": "L", "right": "R", "center": "C", "centre": "C"}

func endsInDigit(s string) bool {
	return s != "" && s[len(s)-1] >= '0' && s[len(s)-1] <= '9'
}

// repeatsRoute reports a readback that says the route exactly as Ground said
// it, word for word from "via". It overrides the letter check, which could
// otherwise reject a perfect readback it failed to parse.
func repeatsRoute(instruction, transcript string) bool {
	words := func(text string) []string {
		return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
	}
	said := words(instruction)
	start := -1
	for i, word := range said {
		if word == "via" {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return false
	}
	route := said[start:]
	for i, word := range route {
		if word == "hold" || word == "follow" || word == "give" {
			route = route[:i]
			break
		}
	}
	if len(route) == 0 {
		return false
	}
	return strings.Contains(" "+strings.Join(words(transcript), " ")+" ", " "+strings.Join(route, " ")+" ")
}
