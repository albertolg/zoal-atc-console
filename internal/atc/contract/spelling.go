package contract

import (
	"maps"
	"strings"
)

// The ICAO spelling alphabet.
//
// A pilot says a fix, a taxiway or a callsign one letter at a time and the
// transcriber writes the words down: "information Bravo", "gate foxtrot niner".
// Every seat turns such a word back into its letter from this one table. How
// far a misheard word may be from the alphabet stays with each seat, because
// the right tolerance depends on what is being read.
//
// Both spellings of a letter are here because transcripts contain both: "Alfa"
// and "Alpha", "Juliet" and "Juliett", "Whiskey" and "Whisky", "X-ray" and
// "Xray".

// spellingAlphabet maps a word of the alphabet to the letter it stands for,
// keyed upper case. It is unexported so that no seat can change it for the
// others.
var spellingAlphabet = map[string]string{
	"ALPHA": "A", "ALFA": "A", "BRAVO": "B", "CHARLIE": "C", "DELTA": "D",
	"ECHO": "E", "FOXTROT": "F", "GOLF": "G", "HOTEL": "H", "INDIA": "I",
	"JULIETT": "J", "JULIET": "J", "KILO": "K", "LIMA": "L", "MIKE": "M",
	"NOVEMBER": "N", "OSCAR": "O", "PAPA": "P", "QUEBEC": "Q", "ROMEO": "R",
	"SIERRA": "S", "TANGO": "T", "UNIFORM": "U", "VICTOR": "V", "WHISKEY": "W",
	"WHISKY": "W", "XRAY": "X", "X-RAY": "X", "YANKEE": "Y", "ZULU": "Z",
}

// SpelledLetter is the letter a spelling-alphabet word stands for, and whether
// the word is one at all. Case does not matter. Only exact words match: a seat
// that accepts a near miss measures it against SpellingAlphabet itself.
func SpelledLetter(word string) (string, bool) {
	letter, known := spellingAlphabet[strings.ToUpper(word)]
	return letter, known
}

// SpellingAlphabet is a copy of the alphabet, keyed upper case, for a seat that
// measures a misheard word against it.
func SpellingAlphabet() map[string]string {
	out := make(map[string]string, len(spellingAlphabet))
	maps.Copy(out, spellingAlphabet)
	return out
}

// LetterWord is one upper-case letter as a seat says it in a value: a taxiway,
// an information code, an identifier. Anything else is nothing, as with
// DigitWord. It differs from the callsign alphabet in two spellings, "Alpha"
// and "Xray".
func LetterWord(char rune) string {
	switch {
	case char == 'A':
		return "Alpha"
	case char == 'X':
		return "Xray"
	case char > 'A' && char <= 'Z':
		return callsignAlphabet[char-'A']
	}
	return ""
}
