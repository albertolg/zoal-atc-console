package flightreplay

import (
	"sync"
	"time"
)

// The replay's own clock, and the reason an eighty-minute flight takes minutes
// rather than eighty of them.
//
// Deadlines in this console are armed from event time — a readback window opens
// when the pilot could hear the words, not when the worker got round to it —
// and `activation.WorkerConfig.Now` is what decides whether one has come due.
// Give that a clock the replay advances and a reminder armed for twenty-six
// seconds of a pilot's time fires after twenty-six seconds of a pilot's time,
// however long the model took to answer in the room.
//
// Wall time is still wall time everywhere else. This does not pretend to
// suspend the world: it decides when a deadline about the pilot has passed, and
// that is the only question it is asked.
type clock struct {
	mutex sync.RWMutex
	at    time.Time
}

func newClock(at time.Time) *clock { return &clock{at: at} }

// Now is what the activation worker asks.
func (c *clock) Now() time.Time {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	return c.at
}

// Advance moves the clock forward to a moment in the flight. It never goes
// back: records arrive in time order and a clock that stepped backwards would
// un-fire a deadline that had already passed.
func (c *clock) Advance(to time.Time) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if to.After(c.at) {
		c.at = to
	}
}
