package aipilot

import (
	"sort"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// SeatMenu is one seat's latest menu on a channel, when it last offered
// something new, and when it was last published at all.
type SeatMenu struct {
	Menu    panel.PilotMenu `json:"menu"`
	ShownAt time.Time       `json:"shown_at,omitzero"`
	Seen    time.Time       `json:"seen,omitzero"`
}

// seatFresh is how much longer ago than the channel's latest a seat's menu
// may have been published and still be decided on. A position publishes
// after every turn and every position report; one that has stopped has let
// the aircraft go, and its last menu is not the channel's any more.
const seatFresh = 2 * time.Minute

// seatOf names the seat a menu is from.
func seatOf(menu panel.PilotMenu) string {
	if menu.Station != "" {
		return menu.Station
	}
	return string(menu.Role)
}

// onChannel is the menu the pilot decides on for a channel, of every seat's
// there: one owed a readback first, then one expecting a call, then the one
// that last offered something new. A seat that merely published its menu
// again does not take the channel back.
func (m *pilotMind) onChannel(channel contract.FrequencyHz) (SeatMenu, bool) {
	var best SeatMenu
	bestRank, found := -1, false
	var latest time.Time
	keys := make([]string, 0, len(m.seats[channel]))
	for key, seat := range m.seats[channel] {
		keys = append(keys, key)
		if seat.Seen.After(latest) {
			latest = seat.Seen
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		seat := m.seats[channel][key]
		if latest.Sub(seat.Seen) > seatFresh {
			continue
		}
		rank := 0
		for _, item := range seat.Menu.Items {
			switch {
			case item.Readback && !m.mind.readIntoSilence(item):
				rank = max(rank, 2)
			case item.Expected:
				rank = max(rank, 1)
			}
		}
		if !found || rank > bestRank || (rank == bestRank && seat.ShownAt.After(best.ShownAt)) {
			best, bestRank, found = seat, rank, true
		}
	}
	return best, found
}

// sameCalls is whether two menus offer the same calls on the same channel.
func sameCalls(a, b panel.PilotMenu) bool {
	if a.FrequencyHz != b.FrequencyHz || a.Role != b.Role || len(a.Items) != len(b.Items) {
		return false
	}
	for i := range a.Items {
		x, y := a.Items[i], b.Items[i]
		if x.Key != y.Key || x.Readback != y.Readback || x.Expected != y.Expected || len(x.Options) != len(y.Options) {
			return false
		}
	}
	return true
}
