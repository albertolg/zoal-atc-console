package center

import (
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A fix spelled in the phonetic alphabet is read letter by letter here and not
// by the model, which can write a letter nobody said.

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

// spokenFix is a point said the way a controller says it. A five-letter
// waypoint is pronounced as a word. A navaid's identifier of three letters or
// fewer is spelled in the phonetic alphabet, and so is anything carrying a
// digit: "proceed direct Uniform Quebec Quebec".
func spokenFix(ident string) contract.Words {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	if len(ident) > 3 && !strings.ContainsFunc(ident, unicode.IsDigit) {
		return func(contract.Language) string { return ident }
	}
	return spelled(ident)
}
