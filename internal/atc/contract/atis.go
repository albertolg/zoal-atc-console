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
// ATIS differs by seat and by situation: Delivery asks a pilot to advise they
// have it, and gives the conditions instead to one who cannot receive it (2-9-2
// c.2).
//
// The weather behind it is the field's own observation and the runway is the
// field's own configuration. The letter is maintained by this console, because
// X-Plane publishes an ATIS frequency but no ATIS content.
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
// Any case and the phonetic word are both accepted, because a pilot says
// "Bravo" and a transcriber may write either. Saying nothing does not match.
func (b *Broadcast) Has(stated string) bool {
	if b.Letter == "" {
		return false
	}
	return NormalizeInformationLetter(stated) == b.Letter
}

// ATIS is the terminal information published at a field.
//
// A field that broadcasts none is reported as not found. An error means the
// source is unavailable, which is never the same answer: a controller may only
// say "this airport has no ATIS" when that is known.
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
// "information Bravo", "information B" and "Information bravo." all give "B".
func NormalizeInformationLetter(stated string) string {
	// Read from the end, because the letter follows the word "information".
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
