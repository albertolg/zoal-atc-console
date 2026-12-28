package aipilot

import (
	"maps"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// MindSnapshot is one pilot's memory as data, so the console that flies the
// aircraft on has the same pilot: what it was told and has not yet done, the
// menus it has seen, and what it last pressed. Without it a resumed pilot would
// neither read back nor fly an instruction heard before the handover.
type MindSnapshot struct {
	Mind    Mind               `json:"mind"`
	Heard   time.Time          `json:"heard,omitzero"`
	Shown   time.Time          `json:"shown,omitzero"`
	HeardID string             `json:"heard_id,omitempty"`
	Owed    []contract.Element `json:"owed,omitempty"`
	Due     time.Time          `json:"due,omitzero"`
	Action  Action             `json:"action"`
	Waiting time.Time          `json:"waiting,omitzero"`
	Wanted  time.Time          `json:"wanted,omitzero"`
	GaveUp  bool               `json:"gaveUp,omitempty"`
	Asked   time.Time          `json:"asked,omitzero"`
	// ReadyAt is when a departure makes its first call (Pilots.ReadyAt).
	ReadyAt time.Time `json:"ready_at,omitzero"`
	// Takeoff is a takeoff clearance heard and not used yet.
	Takeoff takeoffClearance `json:"takeoff,omitzero"`
	// Seats is every seat's menu on every channel. Menus and ShownAt are the
	// one per channel the pilot decided on, read only from a snapshot that has
	// no Seats.
	Seats   map[contract.FrequencyHz]map[string]SeatMenu `json:"seats,omitempty"`
	Menus   map[contract.FrequencyHz]panel.PilotMenu     `json:"menus,omitempty"`
	ShownAt map[contract.FrequencyHz]time.Time           `json:"shown_at,omitempty"`
}

// Snapshot is one pilot's memory, false for a flight with no pilot yet.
func (p *Pilots) Snapshot(flightID string) (MindSnapshot, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m, found := p.minds[flightID]
	if !found {
		return MindSnapshot{}, false
	}
	out := MindSnapshot{
		Mind: m.mind, Heard: m.heard, Shown: m.shown, HeardID: m.heardID,
		Owed: append([]contract.Element(nil), m.owed...), Due: m.due, Action: m.action,
		Waiting: m.waiting, Wanted: m.wanted, GaveUp: m.gaveUp, Asked: m.asked,
		ReadyAt: m.readyAt, Takeoff: m.takeoff,
	}
	if m.mind.Menu != nil {
		menu := *m.mind.Menu
		out.Mind.Menu = &menu
	}
	if m.seats != nil {
		out.Seats = map[contract.FrequencyHz]map[string]SeatMenu{}
		out.Menus, out.ShownAt = map[contract.FrequencyHz]panel.PilotMenu{}, map[contract.FrequencyHz]time.Time{}
		for channel, seats := range m.seats {
			out.Seats[channel] = map[string]SeatMenu{}
			maps.Copy(out.Seats[channel], seats)
			if seat, held := m.onChannel(channel); held {
				out.Menus[channel], out.ShownAt[channel] = seat.Menu, seat.ShownAt
			}
		}
	}
	return out, true
}

// Resume gives a flight the pilot a snapshot was taken of.
func (p *Pilots) Resume(flightID string, s MindSnapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := &pilotMind{
		mind: s.Mind, heard: s.Heard, shown: s.Shown, heardID: s.HeardID,
		owed: append([]contract.Element(nil), s.Owed...), due: s.Due, action: s.Action,
		waiting: s.Waiting, wanted: s.Wanted, gaveUp: s.GaveUp, asked: s.Asked,
		readyAt: s.ReadyAt, takeoff: s.Takeoff,
	}
	switch {
	case s.Seats != nil:
		m.seats = map[contract.FrequencyHz]map[string]SeatMenu{}
		for channel, seats := range s.Seats {
			m.seats[channel] = map[string]SeatMenu{}
			maps.Copy(m.seats[channel], seats)
		}
	case s.Menus != nil:
		m.seats = map[contract.FrequencyHz]map[string]SeatMenu{}
		for channel, menu := range s.Menus {
			m.seats[channel] = map[string]SeatMenu{seatOf(menu): {Menu: menu, ShownAt: s.ShownAt[channel], Seen: s.ShownAt[channel]}}
		}
	}
	p.minds[flightID] = m
}
