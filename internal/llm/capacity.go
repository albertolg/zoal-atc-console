package llm

import (
	"context"
	"slices"
	"sync"
)

// capacity is how many calls one console has at the provider at once, and who
// goes next (docs/architecture/pilot-priority.md).
//
// Calls for aircraft the console flies never take the last place, so a real
// pilot's call starts at once unless other real pilots hold every one. With a
// single place there is nothing to keep back, and only the order applies: a
// real pilot waiting goes before every AI aircraft waiting, and within each
// the first to ask goes first. A call already running is never cut short.
type capacity struct {
	limit, simulatedLimit int

	mu                 sync.Mutex
	running, simulated int
	// pilots and fleet are the calls waiting, each closed when it may start.
	pilots, fleet []chan struct{}
}

func newCapacity(limit int) *capacity {
	return &capacity{limit: limit, simulatedLimit: max(limit-1, 1)}
}

// acquire waits for a place until ctx ends. A caller given one releases it.
func (c *capacity) acquire(ctx context.Context, simulated bool) error {
	turn := make(chan struct{})
	c.mu.Lock()
	queue := c.queue(simulated)
	*queue = append(*queue, turn)
	c.admit()
	c.mu.Unlock()

	select {
	case <-turn:
		return nil
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if at := slices.Index(*queue, turn); at >= 0 {
		*queue = slices.Delete(*queue, at, at+1)
	} else {
		// Given a place in the moment its caller stopped waiting.
		c.leave(simulated)
	}
	return ctx.Err()
}

func (c *capacity) release(simulated bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.leave(simulated)
}

func (c *capacity) queue(simulated bool) *[]chan struct{} {
	if simulated {
		return &c.fleet
	}
	return &c.pilots
}

func (c *capacity) leave(simulated bool) {
	c.running--
	if simulated {
		c.simulated--
	}
	c.admit()
}

// admit starts every waiting call there is a place for. mu is held.
func (c *capacity) admit() {
	for c.running < c.limit && len(c.pilots) > 0 {
		c.running++
		close(c.pilots[0])
		c.pilots = c.pilots[1:]
	}
	for c.running < c.limit && c.simulated < c.simulatedLimit && len(c.fleet) > 0 {
		c.running++
		c.simulated++
		close(c.fleet[0])
		c.fleet = c.fleet[1:]
	}
}
