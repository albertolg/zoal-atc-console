package contract_test

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestSpelledLetter(t *testing.T) {
	for _, tt := range []struct {
		said string
		want string
		ok   bool
	}{
		{"BRAVO", "B", true},
		{"bravo", "B", true},
		{"Bravo", "B", true},
		// Both spellings are said, by pilots and by transcribers.
		{"ALFA", "A", true},
		{"ALPHA", "A", true},
		{"JULIET", "J", true},
		{"JULIETT", "J", true},
		{"WHISKY", "W", true},
		{"WHISKEY", "W", true},
		{"XRAY", "X", true},
		{"X-RAY", "X", true},
		// A word that is not in the alphabet is not a letter, however close it
		// looks. A seat that will take a bent word measures it itself.
		{"SYRIA", "", false},
		{"BRA", "", false},
		{"BRAVOS", "", false},
		{"", "", false},
	} {
		got, ok := contract.SpelledLetter(tt.said)
		if got != tt.want || ok != tt.ok {
			t.Errorf("SpelledLetter(%q) = %q, %v; want %q, %v", tt.said, got, ok, tt.want, tt.ok)
		}
	}
}

// The alphabet is published and every seat reads it from here, so the table is
// worth pinning. A seat that typed its own copy again would drift from this
// one: that is how Runtime came to have no WHISKY and no X-RAY, and a callsign
// said "Whiskey" read as the word rather than the letter.
func TestSpellingAlphabetIsThePublishedOne(t *testing.T) {
	seen := map[string]bool{}
	for word, letter := range contract.SpellingAlphabet() {
		if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'Z' {
			t.Errorf("%q stands for %q, which is not a letter", word, letter)
			continue
		}
		seen[letter] = true
	}
	for char := 'A'; char <= 'Z'; char++ {
		if !seen[string(char)] {
			t.Errorf("no word of the alphabet stands for %c", char)
		}
	}
}

// The table is one fact shared by every seat, so what a seat is handed is a
// copy and changing it changes nothing for the others.
func TestSpellingAlphabetIsACopy(t *testing.T) {
	handed := contract.SpellingAlphabet()
	handed["ZULU"] = "N"
	delete(handed, "ALFA")
	if letter, ok := contract.SpelledLetter("ZULU"); !ok || letter != "Z" {
		t.Errorf("ZULU is %q, %v after the handed-out table was edited", letter, ok)
	}
	if letter, ok := contract.SpelledLetter("ALFA"); !ok || letter != "A" {
		t.Errorf("ALFA is %q, %v after the handed-out table was edited", letter, ok)
	}
}
