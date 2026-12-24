package contract

import (
	"context"
	"slices"
	"time"
)

// Broadcast is the terminal information a field is putting out, as a controller
// needs to reason about it.
//
// It carries facts and not a spoken sentence. What a controller says about an
// ATIS differs by seat and by situation — Delivery asks a pilot to advise they
// have it, and gives the conditions instead to one who cannot receive it
// (2-9-2 c.2) — and phraseology belongs to the role that speaks.
//
// The weather behind it is the field's own real observation and the runway is
// the field's own configuration. The letter is the one thing this console
// maintains, because X-Plane publishes an ATIS frequency and no ATIS: there is
// no letter to read anywhere, and a facility broadcasting conditions without
// one is not something a pilot can report back.
type Broadcast struct {
	Facility string `json:"facility"`
	// FrequencyHz is the published channel the field broadcasts on, which is
	// what a controller tells a pilot to go and listen to.
	FrequencyHz FrequencyHz `json:"frequency_hz,omitempty"`
	// Letter is the information code, "A" to "Z". Empty means the field
	// publishes an ATIS and this console has nothing current to build one from,
	// which is not the same as the field having none.
	Letter string `json:"letter,omitempty"`
	// RunwayInUse is the end this field is working: the one Ground taxies to
	// and Tower clears onto.
	RunwayInUse string    `json:"runway_in_use,omitempty"`
	ObservedAt  time.Time `json:"observed_at"`
}

// Current reports whether this broadcast has an information letter a pilot
// could have heard and repeated.
func (b *Broadcast) Current() bool { return b.Letter != "" }

// Has reports whether a letter a pilot stated is the one being broadcast.
//
// Case and the phonetic word are both accepted, because a pilot says "Bravo"
// and a transcriber may write either. A pilot who said nothing has not said the
// current letter, which is the whole point of asking.
func (b *Broadcast) Has(stated string) bool {
	if b.Letter == "" {
		return false
	}
	return NormalizeInformationLetter(stated) == b.Letter
}

// ATIS is the terminal information published at a field.
//
// Absent rather than empty for a field that broadcasts none: "this airport has
// no ATIS" is a statement a controller may only make when it is true, and a
// console that cannot reach its own weather has not learned that. An error is
// the source being unavailable and is never the same answer as no service.
type ATIS interface {
	Current(ctx context.Context, airportID string) (Broadcast, bool, error)
}

// ATISFunc adapts a function to the port.
type ATISFunc func(ctx context.Context, airportID string) (Broadcast, bool, error)

func (f ATISFunc) Current(ctx context.Context, airportID string) (Broadcast, bool, error) {
	return f(ctx, airportID)
}

// NormalizeInformationLetter turns what a pilot said into a single letter, or
// empty when they did not say one.
//
// A transcriber writes "information Bravo", "information B", and occasionally
// "Information bravo." — all of which are the same fact, and none of which is a
// letter until something normalises it.
func NormalizeInformationLetter(stated string) string {
	// The last word, because the letter is the last thing said: a pilot reports
	// "information Bravo" and the word in front of it is the word "information".
	for _, word := range reverse(words(stated)) {
		if word == "INFORMATION" || word == "INFO" {
			continue
		}
		if letter, phonetic := SpelledLetter(word); phonetic {
			return letter
		}
		if len(word) == 1 && word[0] >= 'A' && word[0] <= 'Z' {
			return word
		}
		return ""
	}
	return ""
}

// words splits on anything that is not a letter or a hyphen, upper-casing as it
// goes, so "Information Bravo." and "information, x-ray" both come apart the
// way they were said.
func words(stated string) []string {
	var out []string
	current := make([]rune, 0, 12)
	flush := func() {
		if len(current) > 0 {
			out = append(out, string(current))
			current = current[:0]
		}
	}
	for _, char := range stated {
		switch {
		case char >= 'a' && char <= 'z':
			current = append(current, char-32)
		case char >= 'A' && char <= 'Z', char == '-':
			current = append(current, char)
		default:
			flush()
		}
	}
	flush()
	return out
}

func reverse(in []string) []string {
	out := make([]string, 0, len(in))
	for _, i := range slices.Backward(in) {
		out = append(out, i)
	}
	return out
}
