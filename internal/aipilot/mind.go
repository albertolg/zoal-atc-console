package aipilot

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// Mind is what one AI pilot knows.
type Mind struct {
	// Tuned is the channel its radio is on.
	Tuned contract.FrequencyHz
	// Menu is the latest menu of the position on Tuned, nil before one.
	Menu *panel.PilotMenu
	// Contact is a channel it heard it was to contact, until it is on it.
	Contact contract.FrequencyHz
	// Answered is the menu revision it last pressed on, and AnsweredOn the
	// channel and position that menu was: it does not press there again
	// until that position answers with a newer one. Revisions are each
	// position's own, so another's mean nothing here.
	Answered   uint64
	AnsweredOn contract.FrequencyHz
	AnsweredBy contract.Role
	// Pressed is whether it has pressed since the menu at Answered.
	Pressed bool
	// Heard counts the transmissions addressed to it that it heard play.
	// ReadBack is the key of the last readback it pressed and ReadBackHeard the
	// count when it did: it does not give the same readback again until it has
	// heard something more, however often the menu still offers it.
	Heard         uint64
	ReadBack      string
	ReadBackHeard uint64
	// PressedAt is when it last pressed (the driver stamps it), PressedKey
	// what, and PressedHeard the Heard count then. Repeats is how often it
	// has made that call again for want of an answer (Repeat).
	PressedAt    time.Time `json:",omitzero"`
	PressedKey   string    `json:",omitempty"`
	PressedHeard uint64    `json:",omitempty"`
	Repeats      int       `json:",omitempty"`
	// TrafficReported is cleared once this traffic stop ends.
	StoppedForTraffic bool `json:"-"`
	TrafficReported   bool `json:",omitempty"`
	// Echoes is how often it has made its last call again after the position
	// answered it and still offered the same call (Echoing).
	Echoes int `json:",omitempty"`
}

// echoedOut is whether pressing this item would make again a call the position
// has answered, and gone on asking for, MaxEchoes times. Such a position is at
// fault, and calling again would only repeat for as long as it keeps offering
// the call.
func (m *Mind) echoedOut(item panel.PilotMenuItem) bool {
	return !item.Readback && item.Key == m.PressedKey && m.Heard != m.PressedHeard && m.Echoes >= MaxEchoes
}

// readIntoSilence is whether reading this item back would repeat the last
// readback with nothing heard since it.
func (m *Mind) readIntoSilence(item panel.PilotMenuItem) bool {
	return m.ReadBack != "" && item.Key == m.ReadBack && m.Heard == m.ReadBackHeard
}

// Pressing records the action pressed on the current menu: nothing more is
// pressed on it, and a readback is not pressed again until something is
// heard.
func (m *Mind) Pressing(action Action) Mind {
	next := *m
	if next.Menu != nil {
		next.Answered, next.AnsweredOn, next.AnsweredBy, next.Pressed = next.Menu.Revision, next.Menu.FrequencyHz, next.Menu.Role, true
	}
	if action.Kind == Press && action.Readback {
		next.ReadBack, next.ReadBackHeard = action.Item.Key, next.Heard
	}
	if action.Kind == Press {
		if action.Item.Key == trafficReport {
			next.TrafficReported = true
		}
		switch {
		case action.Item.Key != next.PressedKey || action.Readback:
			next.Repeats, next.Echoes = 0, 0
		case next.Heard != next.PressedHeard:
			// The same call again, after the position answered it.
			next.Echoes++
		}
		next.PressedKey, next.PressedHeard = action.Item.Key, next.Heard
		if action.Readback {
			next.PressedKey = ""
		}
	}
	return next
}
