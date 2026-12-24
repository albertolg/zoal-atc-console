package routing

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// OfferedMenus is the menu each position last offered a flight, as the
// runtime sent it to the cockpit. Optional: without it a press reaches the
// seat whose button it was, as it always has.
type OfferedMenus interface {
	OfferedMenu(ctx context.Context, flightID string, role contract.Role, stationID string) (contract.Menu, bool, error)
}

// SameCall is the calling seat's key for the call a pilot pressed on another
// seat's menu, where both seats offered it under one label.
//
// The cockpit draws every seat on a channel as one menu with one button per
// label (zoal-atc HudCalls::merge). Where two seats offer the same call, the
// pilot pressed one button for both, and the seat it was drawn from says
// nothing about whom they were calling. Out of Seville on 30 November Tower
// handed MML101 to Departure on the 128.5 Approach shares. Both offered
// "Check in", and the press reached Approach because its menu had arrived
// last (#1256).
//
// A pilot calls the controller they were told to contact, and control of the
// aircraft is with whoever it was transferred to (FAA JO 7110.65 2-1-17,
// 5-4-5; ICAO Doc 4444 10.1, 10.4; AIM 4-2-3). On a combined position that is
// one person answering whichever name was said, and the seat that answers is
// the one the aircraft was handed to. So a call both seats offered goes where
// the same words spoken would (Directory.Calling). A call only one seat
// offered is still that seat's: after landing on a tower working ground
// control, "Taxi to the gate" is Ground's whoever has the aircraft
// (Directory.Pressed).
func SameCall(pressed, calling contract.Menu, key string) (string, bool) {
	for _, item := range pressed.Items {
		if item.Key == key && len(item.Options) == 0 {
			return keyOfLabel(calling.Items, item.Label, false)
		}
		for _, option := range item.Options {
			if option.Key != key {
				continue
			}
			for _, theirs := range calling.Items {
				if theirs.Label == item.Label && len(theirs.Options) > 0 {
					return keyOfLabel(theirs.Options, option.Label, true)
				}
			}
			return "", false
		}
	}
	return "", false
}

// keyOfLabel is the key of the call under a label: a call itself, or one of
// an item's options.
func keyOfLabel(items []contract.MenuItem, label string, option bool) (string, bool) {
	for _, item := range items {
		if item.Label == label && (option || len(item.Options) == 0) {
			return item.Key, true
		}
	}
	return "", false
}
