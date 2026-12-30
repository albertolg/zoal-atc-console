package aipilot

import (
	"maps"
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
	// UnableApproach is an approach clearance it heard and cannot fly.
	UnableApproach  bool `json:"-"`
	TrafficReported bool `json:",omitempty"`
	// EchoedBy is how often it has made its last call again to each position
	// on Tuned, by seat, after the position answered it and still offered the
	// same call (Echoing). A position it has made the call to at all is in it.
	// It is copied when written, never changed in place, so a snapshot may
	// share it.
	EchoedBy map[string]int `json:",omitempty"`
}

// echoedOut is whether pressing this item would make again a call the position
// has answered, and gone on asking for, MaxEchoes times. Such a position is at
// fault, and calling again would only repeat for as long as it keeps offering
// the call. What another position answered does not count.
func (m *Mind) echoedOut(item panel.PilotMenuItem) bool {
	return !item.Readback && item.Key == m.PressedKey && m.Heard != m.PressedHeard && m.EchoedBy[seatOf(*m.Menu)] >= MaxEchoes
}

// readIntoSilence is whether reading this item back would repeat the last
// readback with nothing heard since it.
func (m *Mind) readIntoSilence(item panel.PilotMenuItem) bool {
	return m.ReadBack != "" && item.Key == m.ReadBack && m.Heard == m.ReadBackHeard
}

// Tuning is the mind with its radio on a channel. On another channel it starts
// its counts again: a check-in there is a first call, however many positions
// answered the same call before, and so is one on a channel it comes back to.
func (m *Mind) Tuning(channel contract.FrequencyHz) Mind {
	next := *m
	if channel != next.Tuned {
		next.Repeats, next.EchoedBy = 0, nil
	}
	next.Tuned = channel
	return next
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
		if action.Item.Key != next.PressedKey || action.Readback {
			next.Repeats, next.EchoedBy = 0, nil
		}
		if !action.Readback {
			next.called()
		}
		next.PressedKey, next.PressedHeard = action.Item.Key, next.Heard
		if action.Readback {
			next.PressedKey = ""
		}
	}
	return next
}

// called counts the call being made to the position on Menu: its first, or the
// same one again, after the position answered it or into silence.
func (m *Mind) called() {
	if m.Menu == nil {
		return
	}
	seat := seatOf(*m.Menu)
	echoes, before := m.EchoedBy[seat]
	switch {
	case !before:
		m.Repeats = 0
	case m.Heard != m.PressedHeard:
		echoes++
	}
	counts := maps.Clone(m.EchoedBy)
	if counts == nil {
		counts = map[string]int{}
	}
	counts[seat] = echoes
	m.EchoedBy = counts
}
