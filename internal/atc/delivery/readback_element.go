package delivery

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// element is one thing a clearance says that a pilot may say back. The shared
// readback package decides whether a readback was good. This list is for what
// Delivery does next: record the element that was wrong and say it correctly.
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
