package contract

import (
	"maps"
	"strings"
)

// The ICAO spelling alphabet, written once.
//
// A pilot says a fix, a taxiway or a callsign one letter at a time and the
// transcriber writes the words down: "information Bravo", "gate foxtrot
// niner", "Romeo India November Tango Echo". Every seat that reads such a word
// back has to turn it into the letter, and each wrote the table out for itself
// until now. They had drifted: Runtime's copy carried no WHISKY and no X-RAY,
// so a callsign said "Whiskey" was read as the word rather than the letter and
// the check that a transmission names its addressee did not see it.
//
// The table is a published fact. It holds no role vocabulary, authorizes
// nothing, and hands back a letter for the role to act on, which is what earns
// it a place here. What a seat allows around it stays in that seat, because
// the seats disagree and should: a bent five-letter name is worth three edits
// in a readback and one in a taxi route.
//
// Both spellings of a letter are here because both are said: "Alfa" and
// "Alpha", "Juliet" and "Juliett", "Whiskey" and "Whisky", "X-ray" and "Xray".

// spellingAlphabet maps a word of the alphabet to the letter it stands for,
// keyed upper case. It is not exported: a seat changes nothing about the
// alphabet, it reads SpelledLetter or takes a copy from SpellingAlphabet.
var spellingAlphabet = map[string]string{
	"ALPHA": "A", "ALFA": "A", "BRAVO": "B", "CHARLIE": "C", "DELTA": "D",
	"ECHO": "E", "FOXTROT": "F", "GOLF": "G", "HOTEL": "H", "INDIA": "I",
	"JULIETT": "J", "JULIET": "J", "KILO": "K", "LIMA": "L", "MIKE": "M",
	"NOVEMBER": "N", "OSCAR": "O", "PAPA": "P", "QUEBEC": "Q", "ROMEO": "R",
	"SIERRA": "S", "TANGO": "T", "UNIFORM": "U", "VICTOR": "V", "WHISKEY": "W",
	"WHISKY": "W", "XRAY": "X", "X-RAY": "X", "YANKEE": "Y", "ZULU": "Z",
}

// SpelledLetter is the letter a spelling-alphabet word stands for, and whether
// the word is one at all. Case does not matter: a transcriber writes "Bravo"
// and "BRAVO" alike, and neither is a different fact.
//
// A word that is not in the alphabet is not a near miss either. A seat that
// will take one measures it against SpellingAlphabet itself, with a distance
// of its own.
func SpelledLetter(word string) (string, bool) {
	letter, known := spellingAlphabet[strings.ToUpper(word)]
	return letter, known
}

// SpellingAlphabet is the alphabet as a table, for the seat that has to measure
// a word the recogniser bent against every word sharing its first letter. The
// keys are upper case and the copy is the caller's: this is one fact, and no
// seat may change it for the others.
func SpellingAlphabet() map[string]string {
	out := make(map[string]string, len(spellingAlphabet))
	maps.Copy(out, spellingAlphabet)
	return out
}

// LetterWord is one upper-case letter as a seat says it in a value: a taxiway,
// an information code, an identifier. Anything else is nothing, as DigitWord
// has it. It is the alphabet a callsign is spelled with, but for two spellings
// the seats have always written their own way: "Alpha" and "Xray".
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
