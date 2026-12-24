// Package conversation keeps the record of what was said on the radio, per
// flight, so a pilot can read back what they have already been told.
//
// It is a projection and nothing else. Every line in it was published by
// somebody with the authority to say it — a transcript by the component that
// heard the pilot, a transmission by the controller that committed it — and
// this package neither decides nor delivers anything. The record exists because
// a radio is a medium with no scrollback: a pilot who missed a taxi route has
// no way to hear it again, and asking the controller to repeat it is the thing
// a written record makes unnecessary.
//
// The record is per flight, and it holds what that pilot heard: what was said
// to them, and what was said on the frequency they were tuned to — another
// aircraft's call and the controller's answer to it, marked as overheard. A
// real radio is a party line, and the clearance for the aircraft ahead is how
// the one behind knows what is happening.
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
// appends one entry per event — never an array, and never by asking.
const PanelEvent = "comm_log"

// SpokenEvent is the name the client raises a pop-out notification on, and it
// carries the same entry. It is a second event rather than a flag on the first
// because the two are read by different things for different reasons: the page
// appends every line to the radio log whether or not the pilot is looking,
// while the notification path exists precisely for when they are not — the
// client raises a toast only for this name, only when the panel is hidden, and
// only when the text is non-empty.
const SpokenEvent = "atc_reply"

// Speaker is who said one line.
const (
	SpeakerPilot = "pilot"
	SpeakerATC   = "atc"
)

// Entry is one thing said, as the panel renders it.
//
// The JSON names are the panel's, not this package's: they are a wire contract
// with the shipped client's page, and a mismatch renders a blank line rather
// than failing anything, which is the kind of break nobody notices.
type Entry struct {
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// SpokenBy is the controller position that transmitted: "ground", "tower".
	// Empty on a pilot's own line.
	SpokenBy contract.Role `json:"spokenBy,omitempty"`
	// Generation and Delivered are the aircraft's acknowledgement of an ATC
	// line. A line the pilot never heard is worth showing as such: it is the
	// difference between "they told me and I missed it" and "nobody told me".
	Generation uint64 `json:"generation,omitempty"`
	Delivered  bool   `json:"delivered,omitempty"`
	// TurnID ties a line to the turn it belongs to, which is what makes a
	// pilot's words and the answer to them one exchange rather than two lines
	// that happen to be adjacent.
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
// said. Pilot transcripts and controller outcomes travel on independent
// streams and can reach the projection in either order. They deliberately
// share the turn's event time, so TurnID is the deterministic tie-breaker and
// the pilot's words precede ATC's answer within the same turn.
//
// Different turns with the same timestamp are ordered by their stable turn ID.
// That case has no finer time evidence, and preserving worker arrival order
// would make the visible record depend on scheduling instead of facts.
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
// because every stream in this console delivers at least once and a pilot
// reading their clearance twice would have no way to know which one was real.
type Log interface {
	Append(ctx context.Context, flightID, entryID string, entry Entry) error
	Read(ctx context.Context, flightID string, limit int) ([]Entry, error)
	// Clear starts the record again from a moment: what was said before it
	// is gone, and a line from before it that arrives late is not recorded.
	// A pilot who pressed "new flight" is on a different journey, and a
	// console knows the flight by its plugin installation, so without this
	// the chat window opened on the last flight's clearance.
	Clear(ctx context.Context, flightID string, from time.Time) error
}
