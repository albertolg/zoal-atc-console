// Package conversation keeps the record of what was said on the radio, per
// flight, so a pilot can read back what they have already been told.
//
// It is a projection: every line was published by the component that heard the
// pilot or by the controller that committed the transmission, and this package
// decides and delivers nothing.
//
// The record is per flight, and it holds what that pilot heard: what was said
// to them, and what was said on the frequency they were tuned to, such as
// another aircraft's call and the controller's answer to it, marked as
// overheard.
package conversation

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PanelEvent is the name the in-sim panel listens for. It is a wire contract
// with the shipped client's page, which keys its radio log on this string and
// appends one entry per event.
const PanelEvent = "comm_log"

// SpokenEvent is the name the client raises a pop-out notification on, and it
// carries the same entry. It is a second event because the page appends every
// PanelEvent to the radio log, while the client raises a toast only for this
// name, only when the panel is hidden, and only when the text is non-empty.
const SpokenEvent = "atc_reply"

// Speaker is who said one line.
const (
	SpeakerPilot = "pilot"
	SpeakerATC   = "atc"
)

// Entry is one thing said, as the panel renders it.
//
// The JSON names are a wire contract with the shipped client's page; a mismatch
// renders a blank line without any error.
type Entry struct {
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// SpokenBy is the controller position that transmitted: "ground", "tower".
	// Empty on a pilot's own line.
	SpokenBy contract.Role `json:"spokenBy,omitempty"`
	// Generation and Delivered are the aircraft's acknowledgement of an ATC
	// line, so the panel can show a line the pilot never heard as undelivered.
	Generation uint64 `json:"generation,omitempty"`
	Delivered  bool   `json:"delivered,omitempty"`
	// TurnID ties a line to the turn it belongs to, which makes a pilot's words
	// and the answer to them one exchange.
	TurnID string `json:"turnId,omitempty"`
	// Overheard is a line said on this pilot's frequency to or by another
	// aircraft. On an overheard pilot line SpokenBy carries that aircraft's
	// callsign, which is how the panel labels it; on an overheard ATC line
	// AddressedTo names who it was for.
	Overheard   bool   `json:"overheard,omitempty"`
	AddressedTo string `json:"addressedTo,omitempty"`
	// Station is the position that said an ATC line, and FrequencyHz the
	// channel a line was said on, so a line can be shown with the position it
	// belongs to rather than only the role. Additive.
	Station     string               `json:"station,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
	// English is an ATC line in English where Text is what the pilot heard
	// in the language they chose. The chat window shows Text; the exchanges
	// a model is handed read English, because that is the language every
	// prompt and the pilot's own words are in. Empty when Text is English.
	English string `json:"english,omitempty"`
	// Language is the language Text is in where English is set.
	Language contract.Language `json:"language,omitempty"`
}

func (e *Entry) Validate() error {
	if e.Kind != SpeakerPilot && e.Kind != SpeakerATC {
		return fmt.Errorf("conversation: %q is nobody who speaks on a radio", e.Kind)
	}
	if strings.TrimSpace(e.Text) == "" {
		return fmt.Errorf("conversation: an entry with no words is not a line")
	}
	if e.At.IsZero() {
		return fmt.Errorf("conversation: an entry needs the time it was said")
	}
	return nil
}

// Chronological returns a detached conversation ordered by when each line was
// said. Pilot transcripts and controller transmissions travel on independent
// streams and can arrive in either order. Lines with the same time are ordered
// by TurnID, and within one turn the pilot's words precede ATC's answer, so the
// record never depends on scheduling.
func Chronological(entries []Entry) []Entry {
	ordered := make([]Entry, len(entries))
	copy(ordered, entries)
	sort.SliceStable(ordered, func(left, right int) bool {
		first, second := ordered[left], ordered[right]
		if !first.At.Equal(second.At) {
			return first.At.Before(second.At)
		}
		if first.TurnID != second.TurnID {
			return first.TurnID < second.TurnID
		}
		if first.Kind != second.Kind {
			return first.Kind == SpeakerPilot
		}
		return false
	})
	return ordered
}

// Log is the durable record. Append is idempotent on the entry's own ID,
// because every stream in this console delivers at least once.
type Log interface {
	Append(ctx context.Context, flightID, entryID string, entry Entry) error
	Read(ctx context.Context, flightID string, limit int) ([]Entry, error)
	// Clear starts the record again from a moment: what was said before it
	// is gone, and a line from before it that arrives late is not recorded.
	// A flight ID is the plugin installation, so without this a new flight
	// would open on the last one's conversation.
	Clear(ctx context.Context, flightID string, from time.Time) error
}
