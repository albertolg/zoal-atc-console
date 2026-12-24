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
	// ReadBack is the key of the last readback it pressed and ReadBackHeard
	// the count when it did: a pilot does not read the same thing back twice
	// into silence, however often the menu still offers it (#1080). It is a
	// count rather than a clock, because "spoken to since" stays true once
	// it is.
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
	// Echoes is how often it has made its last call again after the position
	// answered it and still offered the same call (Echoing).
	Echoes int `json:",omitempty"`
}

// echoedOut is whether pressing this item would make a call the position has
// already answered MaxEchoes times and still asks for. Into Palm Beach the
// position on 123.625 had no airport behind it and answered every check-in
// with "radar contact not established, say position" while still offering the
// check-in; on a channel nobody real was listening to, DAL2912 checked in 216
// times in a minute (#1302). A position that answers a call and asks for it
// again has a bug of its own to find, and the pilot saying it a third time
// will not find it.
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
