package center

import (
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A fix spelled in the phonetic alphabet is read letter by letter, here, and
// not by the model.
//
// Out of Cincinnati AC21 asked for "direct to Romeo India November Tango
// Echo", and the judge wrote the fix as RINTEG: a letter nobody said, a fix
// that does not exist, and "unable direct RINTEG" twice. Turning ICAO's
// spelling alphabet into letters is a table, not a judgement, and a table
// gets it right every time (C49).

// spelledFix is the longest run of two to five spelling-alphabet words in a
// transmission, as letters: "Romeo, India, November, Tango, ECHO" is RINTE.
// Nothing spelled answers empty.
func spelledFix(said string) string {
	var run []rune
	best := ""
	flush := func() {
		if len(run) >= 2 && len(run) <= 5 && len(run) > len(best) {
			best = string(run)
		}
		run = run[:0]
	}
	for token := range strings.FieldsSeq(said) {
		word := strings.ToUpper(strings.TrimFunc(token, func(r rune) bool {
			return !unicode.IsLetter(r) && r != '-'
		}))
		if letter, spelled := contract.SpelledLetter(word); spelled {
			run = append(run, rune(letter[0]))
			continue
		}
		flush()
	}
	flush()
	return best
}

// spokenFix is a point said the way a controller says it.
//
// A five-letter waypoint is a word and is pronounced as one: ANTEG is "ANTEG".
// A navaid's identifier of three letters or fewer is not a word and is spelled
// in the phonetic alphabet, and so is anything carrying a digit: off Vancouver
// "proceed direct UQQ" was read by the voice as one word, where a controller
// says "proceed direct Uniform Quebec Quebec". Departure says its navaids the
// same way.
func spokenFix(ident string) contract.Words {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	if len(ident) > 3 && !strings.ContainsFunc(ident, unicode.IsDigit) {
		return func(contract.Language) string { return ident }
	}
	return spelled(ident)
}
