package contract

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// How a written fact is said on a radio, where every seat says it the same
// way.
//
// These are text mechanics with no role in them, the same kind of helper as
// FrequenciesSaid going the other way: a digit is "niner" and a channel is
// "one two four point six five" whoever is speaking. What a level, a runway or
// a taxiway sounds like differs by seat and by country, so those stay in each
// role's own phraseology.

var spokenDigitWords = [10]string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "niner"}

// DigitWord is one digit as it is said, and nothing for anything else.
func DigitWord(char rune) string {
	if char < '0' || char > '9' {
		return ""
	}
	return spokenDigitWords[char-'0']
}

// SpokenDigits says a number one character at a time, which is how a radio
// says anything that is a label rather than a quantity: a code, a channel, a
// runway. Anything that is not a digit is left out.
func SpokenDigits(value string) string {
	words := make([]string, 0, len(value))
	for _, char := range value {
		if word := DigitWord(char); word != "" {
			words = append(words, word)
		}
	}
	return strings.Join(words, " ")
}

// Spoken is a channel as it is said: 124650000 is "one two four point six
// five". No channel is no words.
func (f FrequencyHz) Spoken() string {
	if f == 0 {
		return ""
	}
	megahertz := strconv.FormatFloat(float64(f)/1e6, 'f', 3, 64)
	whole, fraction, _ := strings.Cut(megahertz, ".")
	fraction = strings.TrimRight(fraction, "0")
	if fraction == "" {
		fraction = "0"
	}
	return SpokenDigits(whole) + " point " + SpokenDigits(fraction)
}

// A readback clock armed with a transmission starts from the moment the pilot
// keyed up, and the pilot cannot read anything back until they have heard the
// whole of it. Out of Ottawa, Departure's "radar contact … climb and maintain
// one two thousand, fly heading two seven five, vectors to TUKIR" took nine
// seconds of model and eleven of voice; the twenty-second window closed at
// 17:03:24.7, the cockpit finished playing it at 17:03:26.4, and "verify
// readback" with the whole clearance again went out before the pilot could say
// a word. How long the window is, and what happens when it closes, are each
// role's own; how long this console's voice takes to say a sentence is one
// fact.
const (
	// spokenWordsPerMinute is how fast this console's voice reads a
	// transmission out. Radio delivery is deliberately unhurried — the FAA's
	// own guidance is a rate a pilot can copy at.
	spokenWordsPerMinute = 150
	// maxSpokenAllowance caps that estimate against a pathological text.
	maxSpokenAllowance = 30 * time.Second
)

// SayingFor is how long this console's voice takes to read a transmission out.
func SayingFor(spoken string) time.Duration {
	words := len(strings.Fields(spoken))
	if words == 0 {
		return 0
	}
	return min(time.Duration(words)*time.Minute/spokenWordsPerMinute, maxSpokenAllowance)
}

// AllowForSaying moves every deadline of the named kind armed with a
// transmission back by the time it takes to say it. The kind is the role's own
// readback timer: which deadlines wait for the voice is the role's decision.
func AllowForSaying(spoken string, timers []TimerChange, kind string) []TimerChange {
	allowance := SayingFor(spoken)
	if allowance == 0 {
		return timers
	}
	out := make([]TimerChange, len(timers))
	for i, timer := range timers {
		if timer.Kind == kind && !timer.Cancel && !timer.Deadline.IsZero() {
			timer.Deadline = timer.Deadline.Add(allowance)
		}
		out[i] = timer
	}
	return out
}

// Repeating reports a phrase of up to four words said three or more times in a
// row, which is whisper looping on audio it cannot read. Numbers are left out,
// because "one one one" is a heading, and so are the distress and urgency
// words, which are said three times on purpose.
func Repeating(text string) bool {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for size := 1; size <= 4; size++ {
		for start := 0; start+3*size <= len(words); start++ {
			phrase := words[start : start+size]
			if sayingNumbers(phrase) || slices.ContainsFunc(phrase, saidThreeTimes) {
				continue
			}
			if slices.Equal(phrase, words[start+size:start+2*size]) &&
				slices.Equal(phrase, words[start+2*size:start+3*size]) {
				return true
			}
		}
	}
	return false
}

func sayingNumbers(words []string) bool {
	for _, word := range words {
		if strings.Trim(word, "0123456789") == "" {
			continue
		}
		switch word {
		case "zero", "one", "two", "three", "tree", "four", "five", "fife", "six",
			"seven", "eight", "nine", "niner", "ten", "hundred", "thousand", "point", "decimal":
			continue
		}
		return false
	}
	return true
}

func saidThreeTimes(word string) bool {
	switch word {
	case "mayday", "pan", "securite":
		return true
	}
	return false
}
