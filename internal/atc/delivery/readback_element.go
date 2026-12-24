package delivery

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// element is one thing a clearance says that a pilot may say back.
//
// The list is short and it is Delivery's, because it is not used to decide
// whether a readback was good — the shared readback package answers that from
// the words. It is used afterwards, for the two things only this role can do
// with the answer: name the element in its own rejection record, and say that
// element correctly on the radio.
type element string

const (
	elementSquawk      element = "squawk"
	elementAltitude    element = "altitude"
	elementDestination element = "destination"
)

func readbackTimer(id string, at time.Time) contract.TimerChange {
	return contract.TimerChange{
		ID: contract.ReadbackTimerID(id), Kind: timerReadbackOverdue, Deadline: at.Add(readbackWindow),
	}
}

func cancelReadbackTimer(id string) contract.TimerChange {
	return contract.TimerChange{ID: contract.ReadbackTimerID(id), Kind: timerReadbackOverdue, Cancel: true}
}
