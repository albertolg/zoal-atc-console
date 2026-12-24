// Package turn owns one pilot turn, from the button going down to the words of
// it on a stream: the radio the pilot keyed, the turn's place in the order the
// pilot spoke, and the transcript, spoken in the cockpit, typed or pressed.
//
// The recording itself never reaches the console; the aircraft transcribes it
// and sends the words. They are carried as words only: intent selection and
// ATC authority stay in controllers.
package turn

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

type Word struct {
	Text       string  `json:"text"`
	StartMS    uint64  `json:"start_ms"`
	EndMS      uint64  `json:"end_ms"`
	Confidence float64 `json:"confidence"`
}

// The streams a transcript travels on. Nothing in the console transcribes: the
// aircraft does, in the cockpit, and the gateway publishes what it heard here.
// The names on the wire date from when the console did, and stay because
// recorded flights and consoles mid-rollout read them.
const (
	CompletedStream  = "stt-completed"
	DeadLetterStream = "stt-dead-letter"
)

// DeadLetter is a turn that will never be transcribed.
//
// It names the turn so that whoever is holding the pilot's next words in order
// can stop waiting for a transcript that is never coming. Without it a turn
// nobody can transcribe costs the turn behind it the whole of routing's gap
// tolerance, and the pilot waits out a timeout for a failure already known.
type DeadLetter struct {
	EntryID  string     `json:"entry_id"`
	EventID  string     `json:"event_id,omitempty"`
	Type     event.Type `json:"event_type,omitempty"`
	Reason   string     `json:"reason"`
	FlightID string     `json:"flight_id,omitempty"`
	Ordinal  uint64     `json:"ordinal,omitempty"`
}

// Transcript is provider evidence, not a controller interpretation.
type Transcript struct {
	Text       string  `json:"text,omitempty"`
	Confidence float64 `json:"confidence"`
	Words      []Word  `json:"words,omitempty"`
	Provider   string  `json:"provider"`
	Model      string  `json:"model"`
	NoSpeech   bool    `json:"no_speech"`
	// Said is a call by button as the pilot heard themselves say it, where
	// they chose another language than English. Text is still the English,
	// and is what every controller reads.
	Said string `json:"said,omitempty"`
	// Datalink is a call by button sent by datalink rather than on the air
	// (contract.MenuItem.Datalink).
	Datalink bool `json:"datalink,omitempty"`
}

func (t *Transcript) Validate() error {
	if strings.TrimSpace(t.Provider) == "" || strings.TrimSpace(t.Model) == "" {
		return fmt.Errorf("turn: provider and model are required")
	}
	if t.Confidence < 0 || t.Confidence > 1 {
		return fmt.Errorf("turn: confidence %v is outside [0,1]", t.Confidence)
	}
	if t.NoSpeech == (strings.TrimSpace(t.Text) != "") {
		return fmt.Errorf("turn: exactly one of transcript text or no_speech is required")
	}
	for _, word := range t.Words {
		if strings.TrimSpace(word.Text) == "" || word.EndMS < word.StartMS || word.Confidence < 0 || word.Confidence > 1 {
			return fmt.Errorf("turn: invalid word timing or confidence")
		}
	}
	return nil
}

const (
	SourceTyped    = "typed"
	SourceAircraft = "aircraft"
	// SourceMenu is a call made by pressing a button a position offered
	// (docs/architecture/pilot-menu.md). The words are that item's sentence
	// and Selection is its key.
	SourceMenu = "menu"
)

// Completed carries original capture/radio/order metadata unchanged alongside
// provider evidence. Routing can reorder by Ordinal before controller input.
type Completed struct {
	TurnID string `json:"turn_id"`
	// Source is voice when absent, because every turn published before
	// there was anything else was one.
	Source      string       `json:"source,omitempty"`
	FlightID    string       `json:"flight_id"`
	SessionID   string       `json:"session_id,omitempty"`
	Sequence    uint64       `json:"sequence"`
	Ordinal     uint64       `json:"ordinal"`
	Radio       RadioCapture `json:"radio"`
	AudioSHA256 string       `json:"audio_sha256"`
	Transcript  Transcript   `json:"transcript"`
	CompletedAt time.Time    `json:"completed_at"`
	// Selection is the key of the menu item a SourceMenu turn pressed.
	Selection string `json:"selection,omitempty"`
	// SelectionRole is the role whose menu drew that item. On a channel two
	// roles share, the press goes to it rather than to whichever of the two
	// the call would otherwise reach, because its key is that role's alone.
	SelectionRole string `json:"selection_role,omitempty"`
}

func (c *Completed) Validate() error {
	if strings.TrimSpace(c.TurnID) == "" || strings.TrimSpace(c.FlightID) == "" || c.Ordinal == 0 {
		return fmt.Errorf("turn: a completed turn's identity and ordinal are required")
	}
	if c.CompletedAt.IsZero() {
		return fmt.Errorf("turn: a completed turn's timestamp is required")
	}
	if (c.Source == SourceMenu) != (strings.TrimSpace(c.Selection) != "") {
		return fmt.Errorf("turn: a pressed call carries the key it pressed, and nothing else does")
	}
	if c.Source != SourceTyped && c.Source != SourceAircraft && c.Source != SourceMenu {
		// Spoken words came from a recording, and the recording is the evidence
		// that they were said at all. Typed words are their own evidence and
		// there is no audio to checksum: requiring one would mean inventing it,
		// which is worse than not having it.
		checksum, err := hex.DecodeString(c.AudioSHA256)
		if err != nil || len(checksum) != sha256.Size {
			return fmt.Errorf("turn: a completed turn's audio evidence is required")
		}
	} else if c.AudioSHA256 != "" {
		return fmt.Errorf("turn: a %s turn has no audio here to have a checksum of", c.Source)
	}
	return c.Transcript.Validate()
}

// NewCompletedEnvelope is a finished turn as it goes on CompletedStream,
// however the pilot made it: spoken in the cockpit, typed or pressed. It
// checks nothing: what a turn that does not Validate is answered with is the
// caller's.
//
// The turn is its own correlation, because what the pilot said and the answer
// to it are one exchange in a trace.
func NewCompletedEnvelope(completed Completed) (event.Envelope, error) {
	envelope, err := event.New(completed.TurnID+":stt-completed", event.TypeTurnCompleted, completed.CompletedAt, completed)
	if err != nil {
		return event.Envelope{}, err
	}
	envelope.FlightID = completed.FlightID
	envelope.CorrelationID = completed.TurnID
	return envelope, nil
}
