package contract

import (
	"slices"
	"time"
)

// ReadbackClock is a role's deadline for hearing an instruction read back:
// its own timer kind and its own window.
//
// How long a pilot is given, and what happens when the window closes, are the
// role's. What is the same for every role is that the deadline belongs to one
// transmission and is named after it, so a readback cancels exactly the clock
// its instruction armed and a reissue arms a new one.
type ReadbackClock struct {
	Kind   string
	Window time.Duration
}

// ReadbackTimerID names the readback deadline of one transmission.
func ReadbackTimerID(transmissionID string) string { return transmissionID + ":readback" }

// Arm starts the window for a transmission from a moment.
func (c *ReadbackClock) Arm(transmissionID string, at time.Time) TimerChange {
	return TimerChange{ID: ReadbackTimerID(transmissionID), Kind: c.Kind, Deadline: at.Add(c.Window)}
}

// Cancel stops it: the instruction was read back, withdrawn or superseded.
func (c *ReadbackClock) Cancel(transmissionID string) TimerChange {
	return TimerChange{ID: ReadbackTimerID(transmissionID), Kind: c.Kind, Cancel: true}
}

// Played restarts the window for the instruction that has just played, where it
// is one of those still waiting to be read back.
//
// The readback window opens when the pilot has heard the transmission, not when
// the position decided it. Into Miami Center decided "climb and maintain flight
// level three seven zero" at 13:41:36, the model and the voice took until
// 13:41:52 to get it into the cockpit, and "verify readback" went out at
// 13:41:57: four seconds after the pilot heard it, in the second their readback
// arrived. An empty ID is an instruction the role is not waiting on.
func (c *ReadbackClock) Played(result DeliveryResult, at time.Time, waiting ...string) []TimerChange {
	if !result.Delivered || result.TransmissionID == "" || !slices.Contains(waiting, result.TransmissionID) {
		return nil
	}
	return []TimerChange{c.Arm(result.TransmissionID, at)}
}
